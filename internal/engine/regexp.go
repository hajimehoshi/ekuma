// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine

import (
	"slices"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/cache"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// regExpCacheLimit bounds the number of compiled patterns that an agent keeps.
const regExpCacheLimit = 1024

// maxRegExpCacheBytes is the maximum total key byte length retained by regExpCache.
const maxRegExpCacheBytes = 256 << 10

// maxRegExpCachePattern is the maximum pattern and flags byte length cached in regExpCache.
const maxRegExpCachePattern = 128 << 10

type regExpCache struct {
	cache cache.SizedFIFO[bytecode.RegExp, *regexp.Regexp]
}

func (c *regExpCache) get(k bytecode.RegExp) *regexp.Regexp {
	re, _ := c.cache.Get(k)
	return re
}

func (c *regExpCache) add(k bytecode.RegExp, re *regexp.Regexp) {
	size := max(len(k.Pattern)+len(k.Flags), re.ByteSize())
	c.cache.Add(k, re, size, regExpCacheLimit, maxRegExpCacheBytes)
}

func (cx *ExecutionContext) regExpShape() *storage.Shape {
	cx.Intrinsic(storage.IntrinsicRegExpPrototype)
	return cx.RegExpShape()
}

// RegExpAlloc implements RegExpAlloc: it returns a RegExp object for the constructor
// newTarget, with an own lastIndex property and no matcher yet.
func (cx *ExecutionContext) RegExpAlloc(newTarget *storage.Object) *storage.Object {
	legacy := newTarget == cx.Intrinsic(storage.IntrinsicRegExp)
	var s *storage.Shape
	if legacy {
		// The prototype property of %RegExp% is neither writable nor configurable.
		s = cx.regExpShape()
	} else {
		proto := cx.GetPrototypeFromConstructor(newTarget, storage.IntrinsicRegExpPrototype)
		s = cx.ShapeFor(proto).With(cx.Key(storage.KeyLastIndex), storage.FlagWritable)
	}
	return storage.NewRegExpObject(s, storage.NewRegExpState(nil, "", "", legacy, cx.realmPart))
}

// RegExpInitialize implements RegExpInitialize for the RegExp object o and returns o.
// It throws a SyntaxError for an invalid pattern or invalid flags.
func (cx *ExecutionContext) RegExpInitialize(o *storage.Object, pattern, flags storage.Value) *storage.Object {
	var r bytecode.RegExp
	if !pattern.IsUndefined() {
		r.Pattern = cx.ToString(pattern)
	}
	if !flags.IsUndefined() {
		r.Flags = cx.ToString(flags)
	}
	st := o.ExtState().(*storage.RegExpState)
	o.SetExtState(cx.newRegExpState(r, st.Legacy(), st.Realm()))
	cx.Set(o, storage.NamedKey(cx.Key(storage.KeyLastIndex)), storage.Number(0))
	return o
}

func (cx *ExecutionContext) newRegExpState(r bytecode.RegExp, legacy bool, realm *storage.RealmPart) *storage.RegExpState {
	r.Pattern = wtf8.Clone(cx, r.Pattern)
	r.Flags = wtf8.Clone(cx, r.Flags)
	re := cx.compileRegExp(r)
	st := storage.NewRegExpState(re, r.Pattern, r.Flags, legacy, realm)
	if literal, ok := re.WholeLiteral(); ok {
		st.SetLiteral(literal, cx.NewString(literal))
	}
	return st
}

// compileRegExp compiles r or throws a SyntaxError.
func (cx *ExecutionContext) compileRegExp(r bytecode.RegExp) *regexp.Regexp {
	cacheable := len(r.Pattern)+len(r.Flags) <= maxRegExpCachePattern
	if cacheable {
		if re := cx.regExps.get(r); re != nil {
			return re
		}
	}
	flags, err := regexp.ParseFlags(r.Flags)
	if err != nil {
		cx.ThrowSyntaxError(err.Error())
	}
	re, err := regexp.Compile(cx, r.Pattern, flags)
	if err != nil {
		cx.ThrowSyntaxError(err.Error())
	}
	if cacheable {
		cx.regExps.add(r, re)
	}
	return re
}

// newRegExpLiteral evaluates the regular expression literal site: it returns a new RegExp object.
func (cx *ExecutionContext) newRegExpLiteral(site *storage.RegExpSite) *storage.Object {
	return storage.NewRegExpObject(cx.regExpShape(), cx.regExpLiteralState(site))
}

// regExpLiteralState returns the state that the RegExp objects of the literal site share.
func (cx *ExecutionContext) regExpLiteralState(site *storage.RegExpSite) *storage.RegExpState {
	if site.State() == nil {
		site.SetState(cx.newRegExpState(site.Literal(), true, cx.realmPart))
	}
	return site.State()
}

// LendRegExpLiterals marks the native function f as one that may receive, as the first argument
// of a call in the current realm written with a regular expression literal there, a RegExp object
// that other evaluations of the literal reuse instead of a new one. Unless f replaces that
// argument by [ExecutionContext.OwnRegExp] before using it, f must not keep it, expose it to script code, or use
// it after running script code.
func (cx *ExecutionContext) LendRegExpLiterals(f *storage.Object) {
	cx.realm.regExpBorrowers = append(cx.realm.regExpBorrowers, f)
}

// LendRegExpLiteralReceivers is like [ExecutionContext.LendRegExpLiterals] for the this value of a method call
// on a regular expression literal.
func (cx *ExecutionContext) LendRegExpLiteralReceivers(f *storage.Object) {
	cx.realm.regExpReceiverBorrowers = append(cx.realm.regExpReceiverBorrowers, f)
}

// lendRegExpLiteral evaluates the regular expression literal site into the register dst of
// regs for the call of the callee in the register callee: dst is the first argument, or the
// this value, which it sets only when [ExecutionContext.regExpLiteralMethodFast] left the lent object there.
func (cx *ExecutionContext) lendRegExpLiteral(regs []storage.Value, dst, callee int32, site *storage.RegExpSite) {
	f := regs[callee].RawObject()
	if dst == callee+2 {
		regs[dst] = storage.RawObjectValue(cx.regExpLiteralFor(f, site, cx.realm.regExpBorrowers))
		return
	}
	if o := regs[dst].RawObject(); o != nil && o == site.Lent() {
		// The register keeps the lent object, without a write barrier, when f borrows it.
		if lent := cx.regExpLiteralFor(f, site, cx.realm.regExpReceiverBorrowers); lent != o {
			regs[dst] = storage.RawObjectValue(lent)
		}
	}
}

// regExpLiteralFor returns the lent object of the literal site, as new, when f is one of
// borrowers and [quiet.Context.UnmodifiedRegExpMatcher] accepts it, or else a new RegExp object.
func (cx *ExecutionContext) regExpLiteralFor(f *storage.Object, site *storage.RegExpSite, borrowers []*storage.Object) *storage.Object {
	if f == nil || !slices.Contains(borrowers, f) {
		return cx.newRegExpLiteral(site)
	}
	o := cx.resetLentRegExp(site)
	if cx.Quiet().UnmodifiedRegExpMatcher(o) == nil {
		return cx.newRegExpLiteral(site)
	}
	return o
}

// resetLentRegExp returns the lent object of the literal site in the state of a new RegExp object.
func (cx *ExecutionContext) resetLentRegExp(site *storage.RegExpSite) *storage.Object {
	o := site.Lent()
	if o == nil {
		lent := *cx.regExpLiteralState(site)
		lent.SetLent(true)
		o = storage.NewRegExpObject(cx.regExpShape(), &lent)
		site.SetLent(o)
		return o
	}
	// A borrower that runs script code may still hold o, but no longer uses it.
	o.RenewRegExp(cx.regExpShape())
	return o
}

// regExpLiteralMethodFast looks up a literal's method without running JavaScript.
func (cx *ExecutionContext) regExpLiteralMethodFast(site *storage.RegExpSite, key *storage.Object, c *storage.PropCache) (storage.Value, *storage.Object, bool) {
	o := cx.resetLentRegExp(site)
	e := c.First()
	if o.Shape() != e.Shape() {
		e = c.Second()
	}
	if o.Shape() == e.Shape() && e.Kind() == storage.CacheProto && e.Epoch() == cx.ProtoEpoch() {
		if validateExec {
			cx.checkEntryRead(nil, 0, storage.RawObjectValue(o), o, key, e)
		}
		return *e.Ref(), o, true
	}
	if v, ok := cx.GetVWithoutCall(storage.RawObjectValue(o), key, c); ok {
		return v, o, true
	}
	return storage.Undefined, nil, false
}

// OwnRegExp returns v, or a new RegExp object for the same literal when v is a RegExp object
// lent under [ExecutionContext.LendRegExpLiterals] or [ExecutionContext.LendRegExpLiteralReceivers].
// v must not have been used since it was lent.
func (cx *ExecutionContext) OwnRegExp(v storage.Value) storage.Value {
	if o := v.RawObject(); o != nil && o.Class() == storage.ClassRegExp {
		if st := o.ExtState().(*storage.RegExpState); st.IsLent() {
			own := *st
			own.SetLent(false)
			return storage.RawObjectValue(storage.NewRegExpObject(cx.regExpShape(), &own))
		}
	}
	return v
}

// IsRegExpOfCurrentRealm reports whether the [[Realm]] of the RegExp object o is the current realm.
func (cx *ExecutionContext) IsRegExpOfCurrentRealm(o *storage.Object) bool {
	return o.ExtState().(*storage.RegExpState).Realm() == cx.realmPart
}

// RegExpFlagsString returns the string of the flags f in the order of the flags getter.
func (cx *ExecutionContext) RegExpFlagsString(f regexp.Flags) storage.Value {
	t := cx.realm.RegExpFlagStrings()
	if t == nil {
		t = new([1 << 8]storage.Value)
		cx.realm.SetRegExpFlagStrings(t)
	}
	v := &t[f]
	if !v.IsString() {
		*v = cx.NewString(wtf8.String(f.String()))
	}
	return *v
}

// LegacyRegExpInput returns the [[RegExpInput]] slot of %RegExp%, or undefined for empty.
func (cx *ExecutionContext) LegacyRegExpInput() storage.Value {
	return cx.realm.LegacyRegExpInput()
}

// InitLegacyRegExpStaticProperties initializes the legacy %RegExp% static slots of cx's realm.
func (cx *ExecutionContext) InitLegacyRegExpStaticProperties() {
	cx.realm.InitLegacyRegExpStaticProperties()
}

// SetLegacyRegExpInput sets the [[RegExpInput]] slot of %RegExp% to the string s.
func (cx *ExecutionContext) SetLegacyRegExpInput(s storage.Value) {
	cx.realm.SetLegacyRegExpInput(s)
}

// LegacyRegExpMatch returns the subject and capture spans of the last match that the legacy
// static properties of %RegExp% show. s is undefined when they are unavailable.
func (cx *ExecutionContext) LegacyRegExpMatch() (s storage.Value, match storage.LegacyRegExpMatch) {
	return cx.realm.LegacyRegExpMatch()
}

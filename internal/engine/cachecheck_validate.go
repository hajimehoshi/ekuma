// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ekumavalidate

package engine

import (
	"fmt"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// This file checks the answers of the caches of property lookups against a lookup that uses no
// cache. The lookup decides by the classes of the objects and not by the shape families, which the
// caches rely on, and changes nothing that JavaScript can observe.

// cacheFailure describes a cache that answered with got where the lookup of key, which is nil when
// the cache is not about a single key, finds want. fp and pc are the instruction, or fp is nil for
// the instruction of the running frame.
func (ag *agent) cacheFailure(fp *storage.FuncProto, pc int, cache string, key *storage.Object, got, want string) string {
	if key != nil {
		cache += " of " + ag.DisplayString(storage.ObjectValue(key))
	}
	msg := storage.CacheMismatch(cache, got, want)
	if fp == nil {
		if len(ag.frames) == 0 {
			return "engine: " + msg
		}
		fr := &ag.frames[len(ag.frames)-1]
		// A frame that runs slow code continues after its instruction.
		fp, pc = fr.fp, max(fr.pc-1, 0)
	}
	return validationFailure(fp, pc, msg)
}

// checkReadHit checks that the property key of v is the data property at ref, or missing when ref
// is the slot for misses.
func (cx *ExecutionContext) checkReadHit(fp *storage.FuncProto, pc int, v storage.Value, key *storage.Object, ref *storage.Value) {
	p := cx.Peek(v, key)
	switch p.Kind() {
	case peekData:
		if ref == p.Slot() && !ref.IsPendingGlobal() && sameBits(*ref, *p.Slot()) {
			return
		}
	case peekMiss, peekNumericMiss:
		if ref == cx.MissHolder().Raw().SlotRef(0) && sameBits(*ref, storage.Undefined) {
			return
		}
	}
	got := "the data property at " + fmt.Sprintf("%p", ref)
	if ref == cx.MissHolder().Raw().SlotRef(0) {
		got = "a miss"
	}
	panic(cx.cacheFailure(fp, pc, "the read cache", key, got, p.String()))
}

// checkEntryRead checks the answer of e, an entry of the kind storage.CacheOwn or
// storage.CacheProto for the shape of o, where reading key from v starts at o.
func (cx *ExecutionContext) checkEntryRead(fp *storage.FuncProto, pc int, v storage.Value, o, key *storage.Object, e *storage.CacheEntry) {
	if e.Kind() == storage.CacheOwn {
		cx.checkReadHit(fp, pc, v, key, o.Raw().SlotRef(int(e.Slot())))
		return
	}
	cx.checkReadHit(fp, pc, v, key, e.Ref())
}

// checkRememberedRead checks that the property key of v is the property q of holder.
func (cx *ExecutionContext) checkRememberedRead(v storage.Value, key, holder *storage.Object, q storage.Prop) {
	if p := cx.Peek(v, key); p.Kind() != peekData && p.Kind() != peekAccessor || p.Holder() != holder || p.Prop() != q || p.Slot().IsPendingGlobal() {
		panic(cx.cacheFailure(nil, 0, "the cache of further shapes", key, fmt.Sprintf("the slot %d of the object %p", q.Slot(), holder), p.String()))
	}
}

// checkGetterHit checks that getter is the getter of the property key of v.
func (cx *ExecutionContext) checkGetterHit(fp *storage.FuncProto, pc int, v storage.Value, key, getter *storage.Object) {
	if p := cx.Peek(v, key); p.Kind() != peekAccessor || p.Slot().Accessor().Getter() != getter {
		panic(cx.cacheFailure(fp, pc, "the getter cache", key, fmt.Sprintf("the getter %p", getter), p.String()))
	}
}

// checkOwnGetterHit checks that the property key of v is the accessor property in the slot of o.
func (cx *ExecutionContext) checkOwnGetterHit(fp *storage.FuncProto, pc int, v storage.Value, key *storage.Object, o *storage.Object, slot int32) {
	ref := o.Raw().SlotRef(int(slot))
	if p := cx.Peek(v, key); p.Kind() != peekAccessor || p.Slot() != ref {
		panic(cx.cacheFailure(fp, pc, "the own getter cache", key, fmt.Sprintf("the accessor property at %p", ref), p.String()))
	}
}

// checkLengthHit checks that n is the implicit length of v.
func (cx *ExecutionContext) checkLengthHit(fp *storage.FuncProto, pc int, v storage.Value, n float64) {
	if p := cx.Peek(v, cx.Key(storage.KeyLength)); p.Kind() != peekLength || p.Length() != n {
		panic(cx.cacheFailure(fp, pc, "the implicit length", nil, fmt.Sprint(n), p.String()))
	}
}

// checkTypedArrayLengthHit checks that n is what the length of the typed array v is.
func (cx *ExecutionContext) checkTypedArrayLengthHit(fp *storage.FuncProto, pc int, v storage.Value, n float64) {
	getter := cx.Intrinsic(storage.IntrinsicTypedArrayPrototypeLengthGetter)
	cx.checkGetterHit(fp, pc, v, cx.Key(storage.KeyLength), getter)
	want := float64(storage.TypedArrayLength(v.RawObject()))
	t := v.RawObject().ExtState().(*storage.TypedArray)
	if t.IsLengthTracking() && t.ArrayBuffer().IsShared() && t.ArrayBuffer().IsResizable() {
		if !(0 <= n && n <= want) {
			panic(cx.cacheFailure(fp, pc, "the typed array length cache", nil, fmt.Sprint(n), fmt.Sprint(want)))
		}
		return
	}
	if n != want {
		panic(cx.cacheFailure(fp, pc, "the typed array length cache", nil, fmt.Sprint(n), fmt.Sprint(want)))
	}
}

// checkStoreHit checks that a store to the property key of v goes to the own writable data
// property in the slot of o.
func (cx *ExecutionContext) checkStoreHit(fp *storage.FuncProto, pc int, v storage.Value, key *storage.Object, o *storage.Object, slot int32) {
	ref := o.Raw().SlotRef(int(slot))
	p := cx.Peek(v, key)
	if !v.IsObject() || p.Kind() != peekData || p.Holder() != v.RawObject() || p.Prop().Flags()&storage.FlagWritable == 0 || p.Slot() != ref {
		panic(cx.cacheFailure(fp, pc, "the store cache", key, fmt.Sprintf("the own data property at %p", ref), p.String()))
	}
}

// checkAddHit checks that a store to the property key of o adds it and gives o the shape next.
func (cx *ExecutionContext) checkAddHit(fp *storage.FuncProto, pc int, o, key *storage.Object, next *storage.Shape) {
	p := cx.PeekFrom(o, key)
	inherited := p.Kind() == peekData && p.Holder() != o && p.Prop().Flags()&storage.FlagWritable != 0
	if p.Kind() != peekMiss && !inherited {
		panic(cx.cacheFailure(fp, pc, "the add cache", key, "a new property", p.String()))
	}
	cx.checkAddedShape(fp, pc, o, key, next)
}

// checkDefineHit checks that defining the data property key of o adds it and gives o the shape
// next.
func (cx *ExecutionContext) checkDefineHit(fp *storage.FuncProto, pc int, o, key *storage.Object, next *storage.Shape) {
	if p, why := cx.PeekOwn(o, key); why != "" {
		panic(cx.cacheFailure(fp, pc, "the define cache", key, "a new property", "an operation of "+why))
	} else if p.Kind() != peekMiss {
		panic(cx.cacheFailure(fp, pc, "the define cache", key, "a new property", p.String()))
	}
	cx.checkAddedShape(fp, pc, o, key, next)
}

// checkAddedShape checks that o can be given the new enumerable, writable and configurable data
// property key by moving it to the shape next.
func (cx *ExecutionContext) checkAddedShape(fp *storage.FuncProto, pc int, o, key *storage.Object, next *storage.Shape) {
	s := o.Shape()
	var want string
	switch {
	case !o.IsExtensible():
		want = "an object that is not extensible"
	case o.IsProto():
		want = "a prototype"
	case s.Private():
		want = "an object with a private shape"
	case o.SlotCount() != int(s.Count()):
		want = fmt.Sprintf("%d slots for %d properties", o.SlotCount(), s.Count())
	case !s.IsAddedDataShape(key, next):
		want = "another shape"
	default:
		return
	}
	panic(cx.cacheFailure(fp, pc, "the cache of the next shape", key, "a new property", want))
}

// checkSetterHit checks that setter is the setter of the property key of v.
func (cx *ExecutionContext) checkSetterHit(fp *storage.FuncProto, pc int, v storage.Value, key, setter *storage.Object) {
	if p := cx.Peek(v, key); !v.IsObject() || p.Kind() != peekAccessor || p.Slot().Accessor().Setter() != setter {
		panic(cx.cacheFailure(fp, pc, "the setter cache", key, fmt.Sprintf("the setter %p", setter), p.String()))
	}
}

// checkGlobalExists checks that the global variable key exists, as c says.
func (cx *ExecutionContext) checkGlobalExists(fp *storage.FuncProto, pc int, key *storage.Object, c *storage.GlobalCache) {
	if p := cx.peekGlobal(key); c.Holder() != cx.realm.Global() || p.Kind() != peekData && p.Kind() != peekAccessor {
		panic(cx.cacheFailure(fp, pc, "the cache of existing globals", key, fmt.Sprintf("a binding of the global object %p", c.Holder()), p.String()))
	}
}

// checkGlobalHit checks that the global variable key is where c says, and that it can be assigned
// if write is set.
func (cx *ExecutionContext) checkGlobalHit(fp *storage.FuncProto, pc int, key *storage.Object, c *storage.GlobalCache, write bool) {
	p := cx.peekGlobal(key)
	if c.Holder() != cx.realm.Global() || p.Kind() != peekData || p.Slot() != c.Ref() || c.Ref().RawObject() == tdzObject || c.Ref().IsPendingGlobal() || write && p.Prop().Flags()&storage.FlagWritable == 0 {
		panic(cx.cacheFailure(fp, pc, "the global cache", key, fmt.Sprintf("the initialized binding at %p of the global object %p", c.Ref(), c.Holder()), p.String()))
	}
}

// peekGlobal looks the global variable key up in the lexical declarations and then in the own
// properties of the global object.
func (cx *ExecutionContext) peekGlobal(key *storage.Object) storage.Peeked {
	r := cx.realm
	if q, ok := r.GlobalLex().Shape().Lookup(key); ok {
		return storage.NewPeekedData(r.GlobalLex(), q)
	}
	p, why := cx.PeekOwn(r.Global(), key)
	if why != "" {
		return storage.NewPeekedOpaque(r.Global(), why)
	}
	return p
}

// checkInstanceofHit checks that r is the result of v instanceof Value{O: c}, whose prototype
// property is in the slot.
func (cx *ExecutionContext) checkInstanceofHit(fp *storage.FuncProto, pc int, v storage.Value, c *storage.Object, slot int32, r bool) {
	ref := c.Raw().SlotRef(int(slot))
	key := cx.WellKnownSymbol(storage.SymbolHasInstance)
	hasInstance := cx.Intrinsic(storage.IntrinsicFunctionPrototypeHasInstance)
	if p := cx.PeekFrom(c, key); p.Kind() != peekData || p.Slot().RawObject() != hasInstance {
		panic(cx.cacheFailure(fp, pc, "the instanceof cache", key, fmt.Sprintf("the function %p", hasInstance), p.String()))
	}
	if c.Fn() == nil || c.Fn().Bound() != nil {
		panic(cx.cacheFailure(fp, pc, "the instanceof cache", nil, "an ordinary function", "another object"))
	}
	cx.checkReadHit(fp, pc, storage.RawObjectValue(c), cx.Key(storage.KeyPrototype), ref)
	want := false
	if v.IsObject() && v.RawObject().Class() != storage.ClassProxy {
		for h := v.RawObject().Shape().Proto(); h != nil && !want; h = h.Shape().Proto() {
			want = h == ref.RawObject()
			if h.Class() == storage.ClassProxy && !want {
				panic(cx.cacheFailure(fp, pc, "the instanceof cache", nil, fmt.Sprint(r), "a proxy on the prototype chain"))
			}
		}
	}
	if v.IsObject() && v.RawObject().Class() == storage.ClassProxy || r != want {
		panic(cx.cacheFailure(fp, pc, "the instanceof cache", nil, fmt.Sprint(r), "another result"))
	}
}

// checkInstanceShape checks that s is the shape of a new instance in the realm r whose prototype
// is proto.
func (cx *ExecutionContext) checkInstanceShape(fp *storage.FuncProto, pc int, proto *storage.Object, r *storage.RealmPart, s *storage.Shape) {
	if !s.IsEmptyOrdinaryRoot(proto, r, cx.space) {
		panic(cx.cacheFailure(fp, pc, "the cache of the instance shape", nil, fmt.Sprintf("a shape for the prototype %p", s.Proto()), fmt.Sprintf("the prototype %p", proto)))
	}
}

// checkReturnedProperty checks the answer of e, the entry of the property that c returns of this.
func (cx *ExecutionContext) checkReturnedProperty(c *storage.FuncProto, this storage.Value, e *storage.CacheEntry) {
	get := c.Code()[1]
	if get.Op != bytecode.OpGetProp {
		panic(validationFailure(c, 1, "the property that the function returns is not read here"))
	}
	cx.contextOf(c.Realm()).checkEntryRead(c, 1, this, this.RawObject(), c.Keys()[get.C], e)
}

func (cx *ExecutionContext) checkLeafBasic(c *storage.FuncProto, f *storage.Object) {
	if !c.InlineFrames() || c.IsGenerator() || c.IsAsync() || f.Fn() == nil || f.Fn().IsClassConstructor() || c.Realm() != cx.realmPart {
		panic(validationFailure(c, 0, "leaf shortcut called on ineligible function"))
	}
}

func (cx *ExecutionContext) checkLeafParamProp(c *storage.FuncProto, f *storage.Object, pv storage.Value, po *storage.Object, e *storage.CacheEntry) {
	cx.checkLeafBasic(c, f)
	get := c.Code()[0]
	if get.Op != bytecode.OpGetProp {
		panic(validationFailure(c, 0, "leaf param prop does not start with OpGetProp"))
	}
	cx.contextOf(c.Realm()).checkEntryRead(c, 0, pv, po, c.Keys()[get.C], e)
}

func (cx *ExecutionContext) checkLeafParamInstanceof(c *storage.FuncProto, f *storage.Object, arg storage.Value, co *storage.Object, r bool) {
	cx.checkLeafBasic(c, f)
	rcx := cx.contextOf(c.Realm())
	rcx.checkGlobalHit(c, 0, c.Keys()[c.Code()[0].B], c.Leaf().Global(), false)
	rcx.checkInstanceofHit(c, 1, arg, co, c.Leaf().Cache().Slot(), r)
}

func (cx *ExecutionContext) checkLeafThisPropLength(c *storage.FuncProto, f *storage.Object, tv storage.Value, to *storage.Object, e *storage.CacheEntry, ao *storage.Object) {
	cx.checkLeafBasic(c, f)
	rcx := cx.contextOf(c.Realm())
	rcx.checkEntryRead(c, 1, tv, to, c.Keys()[c.Code()[1].C], e)
	rcx.checkLengthHit(c, 2, storage.RawObjectValue(ao), float64(ao.Length()))
}

func (cx *ExecutionContext) checkLeafThisPropIndex(c *storage.FuncProto, f *storage.Object, tv storage.Value, to *storage.Object, e *storage.CacheEntry) {
	cx.checkLeafBasic(c, f)
	cx.contextOf(c.Realm()).checkEntryRead(c, 1, tv, to, c.Keys()[c.Code()[1].C], e)
}

func (cx *ExecutionContext) checkLeafThisPropSetGlobal(c *storage.FuncProto, f *storage.Object, tv storage.Value, to *storage.Object, e *storage.CacheEntry) {
	cx.checkLeafBasic(c, f)
	rcx := cx.contextOf(c.Realm())
	rcx.checkGlobalHit(c, 1, c.Keys()[c.Code()[1].B], c.Leaf().Global(), false)
	rcx.checkStoreHit(c, 2, tv, c.Keys()[c.Code()[2].B], to, e.Slot())
}

func (cx *ExecutionContext) checkLeafThisPropBitGlobal(c *storage.FuncProto, f *storage.Object, tv storage.Value, to *storage.Object, e, e2 *storage.CacheEntry) {
	cx.checkLeafBasic(c, f)
	rcx := cx.contextOf(c.Realm())
	rcx.checkEntryRead(c, 1, tv, to, c.Keys()[c.Code()[1].C], e)
	rcx.checkGlobalHit(c, 2, c.Keys()[c.Code()[2].B], c.Leaf().Global(), false)
	rcx.checkStoreHit(c, 4, tv, c.Keys()[c.Code()[4].B], to, e2.Slot())
}

func (cx *ExecutionContext) checkLeafThisPropSetConst(c *storage.FuncProto, f *storage.Object, tv storage.Value, to *storage.Object, e *storage.CacheEntry) {
	cx.checkLeafBasic(c, f)
	cx.contextOf(c.Realm()).checkStoreHit(c, 2, tv, c.Keys()[c.Code()[2].B], to, e.Slot())
}

func (cx *ExecutionContext) checkLeafThisPropBitOrEqGlobal(c *storage.FuncProto, f *storage.Object, tv storage.Value, to *storage.Object, e *storage.CacheEntry) {
	cx.checkLeafBasic(c, f)
	rcx := cx.contextOf(c.Realm())
	rcx.checkEntryRead(c, 1, tv, to, c.Keys()[c.Code()[1].C], e)
	rcx.checkGlobalHit(c, 2, c.Keys()[c.Code()[2].B], c.Leaf().Global(), false)
	rcx.checkGlobalHit(c, 8, c.Keys()[c.Code()[8].B], c.Leaf().Global2(), false)
}

func (cx *ExecutionContext) checkLeafThisPropCmpGlobalProp(c *storage.FuncProto, f *storage.Object, tv storage.Value, to *storage.Object, e1 *storage.CacheEntry, gv storage.Value, goObj *storage.Object, e2 *storage.CacheEntry) {
	cx.checkLeafBasic(c, f)
	rcx := cx.contextOf(c.Realm())
	rcx.checkEntryRead(c, 1, tv, to, c.Keys()[c.Code()[1].C], e1)
	rcx.checkGlobalHit(c, 2, c.Keys()[c.Code()[2].B], c.Leaf().Global(), false)
	rcx.checkEntryRead(c, 3, gv, goObj, c.Keys()[c.Code()[3].C], e2)
}

func (cx *ExecutionContext) checkLeafThisPropSelect(c *storage.FuncProto, f *storage.Object, tv storage.Value, to *storage.Object, e1 *storage.CacheEntry, gv storage.Value, goObj *storage.Object, e2 *storage.CacheEntry, eq bool, e3 *storage.CacheEntry) {
	cx.checkLeafBasic(c, f)
	rcx := cx.contextOf(c.Realm())
	rcx.checkEntryRead(c, 1, tv, to, c.Keys()[c.Code()[1].C], e1)
	rcx.checkGlobalHit(c, 2, c.Keys()[c.Code()[2].B], c.Leaf().Global(), false)
	rcx.checkEntryRead(c, 3, gv, goObj, c.Keys()[c.Code()[3].C], e2)
	selPC := 7
	if eq {
		selPC = 5
	}
	rcx.checkEntryRead(c, selPC, tv, to, c.Keys()[c.Code()[selPC].C], e3)
}

// checkSimpleCtorInstance validates that constructing inst via the SimpleCtor shortcut on fnCode
// matches creating an empty ordinary instance with root/proto and assigning each field in order.
func (cx *ExecutionContext) checkSimpleCtorInstance(fp *storage.FuncProto, pc int, fnCode *storage.FuncProto, f *storage.Object, root *storage.Shape, proto *storage.Object, finalShape *storage.Shape, inst *storage.Object) {
	if f.Fn() == nil || f.Fn().HasFields() {
		panic(validationFailure(fp, pc, "SimpleCtor shortcut used on constructor with class fields"))
	}
	cx.checkInstanceShape(fp, pc, proto, fnCode.Realm(), root)
	sc := fnCode.SimpleCtor()
	if sc == nil {
		panic(validationFailure(fp, pc, "SimpleCtor shortcut used without SimpleCtor metadata"))
	}
	s := root
	for i := range sc.FieldCount() {
		k := sc.FieldKey(i)
		p := cx.PeekFrom(proto, k)
		inherited := p.Kind() == peekData && p.Prop().Flags()&storage.FlagWritable != 0
		if p.Kind() != peekMiss && !inherited {
			panic(cx.cacheFailure(fp, pc, "the SimpleCtor prototype check", k, "writable or absent on prototype", p.String()))
		}
		next := s.With(k, storage.FlagsData)
		if next.Private() || !s.IsAddedDataShape(k, next) {
			panic(cx.cacheFailure(fp, pc, "the SimpleCtor shape chain", k, "added data shape", "mismatch"))
		}
		s = next
	}
	if s != finalShape || inst.Shape() != finalShape {
		panic(validationFailure(fp, pc, "SimpleCtor final shape mismatch"))
	}
	if inst.SlotCount() != sc.FieldCount() {
		panic(validationFailure(fp, pc, fmt.Sprintf("SimpleCtor instance has %d slots, want %d", inst.SlotCount(), sc.FieldCount())))
	}
}

// checkForwardCtor validates the prototype method and Function.prototype.apply resolution of fc,
// and when inst is non-nil validates the constructed SimpleCtor instance.
func (cx *ExecutionContext) checkForwardCtor(fp *storage.FuncProto, pc int, fnCode *storage.FuncProto, root *storage.Shape, proto, applyFn, target *storage.Object, finalShape *storage.Shape, inst *storage.Object) {
	fc := fnCode.ForwardCtor()
	if fc == nil {
		panic(validationFailure(fp, pc, "ForwardCtor shortcut used without ForwardCtor metadata"))
	}
	cx.checkInstanceShape(fp, pc, proto, fnCode.Realm(), root)
	if pm := cx.PeekFrom(proto, fc.MethodKey()); pm.Kind() != peekData || pm.Slot().RawObject() != target {
		panic(cx.cacheFailure(fp, pc, "the ForwardCtor method cache", fc.MethodKey(), fmt.Sprintf("target %p", target), pm.String()))
	}
	if pa := cx.PeekFrom(target, fc.ApplyKey()); pa.Kind() != peekData || pa.Slot().RawObject() != applyFn {
		panic(cx.cacheFailure(fp, pc, "the ForwardCtor apply cache", fc.ApplyKey(), fmt.Sprintf("apply %p", applyFn), pa.String()))
	}
	if inst != nil {
		cx.checkSimpleCtorInstance(fp, pc, target.Fn().Code(), target, root, proto, finalShape, inst)
	}
}

// checkSimpleNewWrapper validates the global lookup, constructor prototype lookup, instance root
// shape, and SimpleCtor instance construction performed by the SimpleNewWrapper shortcut.
func (cx *ExecutionContext) checkSimpleNewWrapper(c *storage.FuncProto, ctor, proto *storage.Object, fnCode *storage.FuncProto, root, finalShape *storage.Shape, inst *storage.Object) {
	nw := c.SimpleNewWrapper()
	if nw == nil {
		panic(validationFailure(c, 0, "SimpleNewWrapper shortcut used without metadata"))
	}
	rcx := cx.contextOf(c.Realm())
	rcx.checkGlobalHit(c, 0, c.Keys()[c.Code()[0].B], nw.Global(), false)
	newPC := 1 + len(nw.Params())
	rcx.checkReadHit(c, newPC, storage.RawObjectValue(ctor), cx.Key(storage.KeyPrototype), ctor.Raw().SlotRef(int(nw.Site().Slot())))
	rcx.checkSimpleCtorInstance(c, newPC, fnCode, ctor, root, proto, finalShape, inst)
}

const peekAccessor = storage.PeekAccessor

const peekData = storage.PeekData

const peekLength = storage.PeekLength

const peekMiss = storage.PeekMiss

const peekNumericMiss = storage.PeekNumericMiss

const peekOpaque = storage.PeekOpaque

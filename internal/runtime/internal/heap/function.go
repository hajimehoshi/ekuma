// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

type classFields struct {
	//ekuma:retention-policy class constructor owns its instance elements for its lifetime
	elems []ClassElement

	//ekuma:retention-policy maps only private accessor keys already stored in elems; lifetime matches class constructor
	accessors map[*Object]int

	// crossRealmEpoch is the SpaceCrossRealmProtoEpoch at which elems' inline caches were last
	// known to be free of foreign-realm references.
	crossRealmEpoch uint64
}

func (cf *classFields) pruneCaches(r *RealmPart) {
	for j := range cf.elems {
		PollerPollAtIndex(&r.Poller, int64(j))
		r.prunePropCache(&cf.elems[j].Cache)
	}
	PollerFinishPollAt(&r.Poller, int64(len(cf.elems)))
	if r.Space != nil {
		cf.crossRealmEpoch = r.Space.crossRealmProtoEpoch
	}
}

// Function is the state of a callable object.
type Function struct {
	// code is the compiled code of a function written in JavaScript.
	code *FuncProto

	// upvals are the variables of enclosing functions that code refers to.
	//ekuma:retention-policy fixed-size captured upvalue slice sized at closure creation; lifetime matches closure
	upvals []*Upvalue

	// info describes a native function. It is nil for any other function.
	info *nativeInfo

	bound *boundFunc

	// home is the object that super property accesses in a method start from.
	home *Object

	// fields are the elements that a class constructor adds to every instance, or nil when
	// there are none.
	fields *classFields

	// shared marks the initial state shared by closures of the same function.
	shared bool

	// materialized is set once the initial properties, such as length and name, exist as slots.
	materialized bool

	// constructor says whether the function can be called with new.
	constructor bool

	// derived marks the constructor of a class with an extends clause.
	derived bool

	// classConstructor marks a function that throws when called without new.
	classConstructor bool

	// scopes points to the dynamic scopes that were open where the function was created,
	// innermost last, or is nil when none were.
	scopes *[]*Object

	// script is the [[ScriptOrModule]] captured on this closure when its FuncProto has none.
	script any
}

func (f *Function) Code() *FuncProto         { return f.code }
func (f *Function) Upvals() []*Upvalue       { return f.upvals }
func (f *Function) Info() *nativeInfo        { return f.info }
func (f *Function) Bound() *boundFunc        { return f.bound }
func (f *Function) Home() *Object            { return f.home }
func (f *Function) HasFields() bool          { return f.fields != nil }
func (f *Function) IsMaterialized() bool     { return f.materialized }
func (f *Function) IsConstructor() bool      { return f.constructor }
func (f *Function) IsDerived() bool          { return f.derived }
func (f *Function) IsClassConstructor() bool { return f.classConstructor }
func (f *Function) Script() any              { return f.script }

// Fields returns the class elements added to every instance of f, or nil.
func (f *Function) Fields() []ClassElement {
	if f.fields == nil {
		return nil
	}
	return f.fields.elems
}

// SyncedFields returns the class elements added to every instance of f after pruning any
// stale cross-realm inline caches when the space's cross-realm prototype epoch has advanced.
func (f *Function) SyncedFields() []ClassElement {
	cf := f.fields
	if cf == nil {
		return nil
	}
	if f.code != nil && f.code.realm != nil && f.code.realm.Space != nil {
		r := f.code.realm
		if cf.crossRealmEpoch != r.Space.crossRealmProtoEpoch {
			cf.pruneCaches(r)
		}
	}
	return cf.elems
}

func (f *Function) currentCrossRealmEpoch() uint64 {
	if f.code != nil && f.code.realm != nil && f.code.realm.Space != nil {
		return f.code.realm.Space.crossRealmProtoEpoch
	}
	return 0
}

func (f *Function) SetHome(home *Object)        { f.home = home }
func (f *Function) SetConstructor(v bool)       { f.constructor = v }
func (f *Function) Scopes() *[]*Object          { return f.scopes }
func (f *Function) SetScopes(scopes *[]*Object) { f.scopes = scopes }
func (f *Function) SetFields(poller poll.Poller, fields []ClassElement) {
	if fields == nil {
		f.fields = nil
		return
	}
	f.fields = &classFields{
		elems:           fields,
		crossRealmEpoch: f.currentCrossRealmEpoch(),
	}
	if f.code != nil {
		f.code.registerClassFields(poller, f.fields)
	}
}
func (f *Function) SetScript(script any) { f.script = script }

// EnsureAccessorIndex returns the private accessor index map for f's fields, building it on first use.
func (f *Function) EnsureAccessorIndex(poller poll.Poller) map[*Object]int {
	if f.fields == nil {
		f.fields = &classFields{
			crossRealmEpoch: f.currentCrossRealmEpoch(),
		}
		if f.code != nil {
			f.code.registerClassFields(poller, f.fields)
		}
	}
	if f.fields.accessors == nil {
		m := poll.MakeMap[*Object, int](poller, 0)
		var pacer poll.Pacer
		for i := range f.fields.elems {
			pacer.Step(poller)
			if f.fields.elems[i].Kind == bytecode.ElemAccessor {
				m[ValueRawObject(f.fields.elems[i].Key)] = i
			}
		}
		pacer.Flush(poller)
		f.fields.accessors = m
	}
	return f.fields.accessors
}

// AddField appends e to the class elements of f.
func (f *Function) AddField(poller poll.Poller, e ClassElement) {
	if f.fields == nil {
		f.fields = &classFields{
			elems:           []ClassElement{e},
			crossRealmEpoch: f.currentCrossRealmEpoch(),
		}
		if f.code != nil {
			f.code.registerClassFields(poller, f.fields)
		}
		return
	}
	elems := f.fields.elems
	if len(elems) == cap(elems) {
		newCap := max(1, cap(elems)*2)
		if cap(elems) >= 8 {
			newCap = cap(elems) + cap(elems)/2
		}
		grown := poll.MakeSliceCap[ClassElement](poller, len(elems), newCap)
		poll.Copy(poller, grown, elems)
		elems = grown
	}
	elems = append(elems, e)
	f.fields.elems = elems
	if f.fields.accessors != nil && e.Kind == bytecode.ElemAccessor {
		f.fields.accessors[ValueRawObject(e.Key)] = len(elems) - 1
	}
}

// NewProxyFunction returns the function state of a callable proxy.
func NewProxyFunction(constructor bool) *Function {
	return &Function{
		info:         &proxyInfo,
		materialized: true,
		constructor:  constructor,
	}
}

// changeableInfo returns the description of the native function f, which must not be a proxy, for
// changing it.
func (f *Function) changeableInfo() *nativeInfo {
	if f.info == &proxyInfo {
		panic("storage: change of the description of a proxy")
	}
	return f.info
}

// NativeName returns the initial value of the property name of the native function f.
func (f *Function) NativeName() wtf8.String {
	if f.info == nil {
		return ""
	}
	return f.info.name
}

// Frameless reports whether f, which may be nil, is a native function whose calls show no frame.
func (f *Function) Frameless() bool {
	return f != nil && f.info != nil && f.info.frameless
}

// CapturedScopes returns the dynamic scopes that were open where f was created, innermost last.
func (f *Function) CapturedScopes() []*Object {
	if f.scopes == nil {
		return nil
	}
	return *f.scopes
}

type boundFunc struct {
	target *Object
	this   Value
	//ekuma:retention-policy immutable bound argument slice sized at Function.prototype.bind; lifetime matches bound function
	args []Value
}

func (b *boundFunc) Target() *Object { return b.target }
func (b *boundFunc) This() Value     { return b.this }
func (b *boundFunc) Args() []Value   { return b.args }

// Upvalue is a variable of an enclosing function. p points to the variable: into the registers
// of that function while it is running, and to val afterwards.
type Upvalue struct {
	p *Value

	// index is the stack index or, for a generator, the register that p points to while the upvalue is open.
	index int
	val   Value
}

// NewOpenUpvalue returns an open upvalue pointing at p at the given stack or register index.
func NewOpenUpvalue(p *Value, index int) *Upvalue {
	return &Upvalue{
		p:     p,
		index: index,
	}
}

// NewClosedUpvalue returns a closed upvalue initialized with v.
func NewClosedUpvalue(v Value) *Upvalue {
	u := &Upvalue{val: v}
	u.p = &u.val
	return u
}

func (u *Upvalue) Ref() *Value       { return u.p }
func (u *Upvalue) Get() Value        { return *u.p }
func (u *Upvalue) Set(v Value)       { *u.p = v }
func (u *Upvalue) Index() int        { return u.index }
func (u *Upvalue) Relocate(p *Value) { u.p = p }

// Close copies the referenced value into u and repoints u at its own storage.
func (u *Upvalue) Close() {
	u.val = *u.p
	u.p = &u.val
}

// InitClosed initializes u in place as a closed upvalue holding v.
func (u *Upvalue) InitClosed(v Value) {
	u.val = v
	u.p = &u.val
}

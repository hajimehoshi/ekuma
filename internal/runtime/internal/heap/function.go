// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// classFieldCaches holds the public-field inline caches for a class constructor,
// separate from classFields so FuncProto.fieldCaches can prune them without strongly
// referencing or shading ClassElement keys, initializers, or decorator closures.
type classFieldCaches struct {
	//ekuma:retention-policy fixed-size per-class public-field inline caches; pruned on cross-realm epoch advance
	caches []PropCache

	// crossRealmEpoch is the SpaceCrossRealmProtoEpoch at which caches were last
	// known to be free of foreign-realm references.
	crossRealmEpoch uint64

	// registered reports whether this classFieldCaches is tracked in FuncProto.fieldCaches.
	registered bool
}

func (fc *classFieldCaches) pruneCaches(r *RealmPart) {
	for j := range fc.caches {
		PollerPollAtIndex(&r.Poller, int64(j))
		r.prunePropCache(&fc.caches[j])
	}
	PollerFinishPollAt(&r.Poller, int64(len(fc.caches)))
	if r.Space != nil {
		fc.crossRealmEpoch = r.Space.crossRealmProtoEpoch
	}
}

func (fc *classFieldCaches) clearCaches(poller poll.Poller, r *RealmPart) {
	var pacer poll.Pacer
	for j := range fc.caches {
		pacer.Step(poller)
		r.clearPropCache(&fc.caches[j])
	}
	pacer.Flush(poller)
	if r != nil && r.Space != nil {
		fc.crossRealmEpoch = r.Space.crossRealmProtoEpoch
	}
	fc.registered = false
}

type classFields struct {
	//ekuma:retention-policy class constructor owns its instance elements for its lifetime
	elems []ClassElement

	//ekuma:retention-policy maps only private accessor keys already stored in elems; lifetime matches class constructor
	accessors map[*Object]int

	// caches holds the public-field inline caches, or nil when the class has no public fields.
	caches *classFieldCaches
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
	//ekuma:retention-policy immutable dynamic scope chain captured by closure for its lifetime
	scopes *[]*Object

	// script is the [[ScriptOrModule]] captured on this closure when its FuncProto has none.
	script any

	// scriptRealm is the owning realm of script, or nil when script has none.
	scriptRealm *RealmPart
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

// SyncedFields returns the class elements and public-field inline caches added to every instance
// of f after pruning any stale cross-realm inline caches when the space's cross-realm prototype
// epoch has advanced.
func (f *Function) SyncedFields() ([]ClassElement, []PropCache) {
	cf := f.fields
	if cf == nil {
		return nil, nil
	}
	fc := cf.caches
	if fc == nil {
		return cf.elems, nil
	}
	if f.code != nil && f.code.realm != nil && f.code.realm.Space != nil {
		r := f.code.realm
		if fc.crossRealmEpoch != r.Space.crossRealmProtoEpoch {
			fc.pruneCaches(r)
		}
	}
	return cf.elems, fc.caches
}

// RegisterFieldCaches records f's public-field inline caches on its FuncProto if not already tracked.
func (f *Function) RegisterFieldCaches(poller poll.Poller) {
	if f.fields == nil || f.fields.caches == nil || f.code == nil {
		return
	}
	fc := f.fields.caches
	if fc.registered {
		return
	}
	f.code.registerClassFieldCaches(poller, fc)
	fc.registered = true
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
func (f *Function) SetFields(poller poll.Poller, fields []ClassElement) bool {
	if fields == nil {
		f.fields = nil
		return true
	}
	if int64(len(fields)) > ListLimit[ClassElement]() {
		return false
	}
	nPublic := 0
	var pacer poll.Pacer
	for i := range fields {
		pacer.Step(poller)
		fields[i].cacheSlot = 0
		if fields[i].isPublicField() {
			nPublic++
		}
	}
	pacer.Flush(poller)
	if int64(nPublic) > ListLimit[PropCache]() {
		return false
	}
	var fc *classFieldCaches
	if nPublic > 0 {
		fc = &classFieldCaches{
			caches:          poll.MakeSlice[PropCache](poller, nPublic),
			crossRealmEpoch: f.currentCrossRealmEpoch(),
		}
		var slot int32
		for i := range fields {
			pacer.Step(poller)
			if fields[i].isPublicField() {
				slot++
				fields[i].cacheSlot = slot
			}
		}
		pacer.Flush(poller)
	}
	f.fields = &classFields{
		elems:  fields,
		caches: fc,
	}
	return true
}
func (f *Function) SetScript(script any, realm *RealmPart) {
	f.script = script
	f.scriptRealm = realm
}

// EnsureAccessorIndex returns the private accessor index map for f's fields, building it on first use.
func (f *Function) EnsureAccessorIndex(poller poll.Poller) map[*Object]int {
	if f.fields == nil {
		f.fields = &classFields{}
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
// It reports false without modifying f when the class element or cache list limit is reached.
func (f *Function) AddField(poller poll.Poller, e ClassElement) bool {
	elemLimit := ListLimit[ClassElement]()
	isPublic := e.isPublicField()
	e.cacheSlot = 0
	var cacheLimit int64
	if isPublic {
		cacheLimit = ListLimit[PropCache]()
	}
	if f.fields == nil {
		if elemLimit <= 0 || (isPublic && cacheLimit <= 0) {
			return false
		}
		var fc *classFieldCaches
		if isPublic {
			fc = &classFieldCaches{
				caches:          poll.MakeSlice[PropCache](poller, 1),
				crossRealmEpoch: f.currentCrossRealmEpoch(),
			}
			e.cacheSlot = 1
		}
		f.fields = &classFields{
			elems:  []ClassElement{e},
			caches: fc,
		}
		return true
	}
	elems := f.fields.elems
	if int64(len(elems)) >= elemLimit {
		return false
	}
	if isPublic {
		nCaches := 0
		if f.fields.caches != nil {
			nCaches = len(f.fields.caches.caches)
		}
		if int64(nCaches) >= cacheLimit {
			return false
		}
	}
	if len(elems) == cap(elems) {
		newCap := max(int64(1), int64(cap(elems))*2)
		if cap(elems) >= 8 {
			newCap = int64(cap(elems)) + int64(cap(elems))/2
		}
		newCap = min(newCap, elemLimit)
		grown := poll.MakeSliceCap[ClassElement](poller, len(elems), newCap)
		poll.Copy(poller, grown, elems)
		elems = grown
	}
	if isPublic {
		fc := f.fields.caches
		if fc == nil {
			fc = &classFieldCaches{
				caches:          poll.MakeSlice[PropCache](poller, 1),
				crossRealmEpoch: f.currentCrossRealmEpoch(),
			}
			f.fields.caches = fc
			e.cacheSlot = 1
		} else {
			caches := fc.caches
			if len(caches) == cap(caches) {
				newCap := max(int64(1), int64(cap(caches))*2)
				if cap(caches) >= 8 {
					newCap = int64(cap(caches)) + int64(cap(caches))/2
				}
				newCap = min(newCap, cacheLimit)
				grown := poll.MakeSliceCap[PropCache](poller, len(caches), newCap)
				poll.Copy(poller, grown, caches)
				caches = grown
			}
			caches = append(caches, PropCache{})
			fc.caches = caches
			e.cacheSlot = int32(len(caches))
		}
	}
	elems = append(elems, e)
	f.fields.elems = elems
	if f.fields.accessors != nil && e.Kind == bytecode.ElemAccessor {
		f.fields.accessors[ValueRawObject(e.Key)] = len(elems) - 1
	}
	return true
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

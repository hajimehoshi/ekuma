// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"math"

	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// BuiltinGlobalSpec describes a standard global property installed lazily on a realm's global object.
type BuiltinGlobalSpec struct {
	Name   wtf8.String
	Flags  uint8
	Family BuiltinFamily
}

const (
	builtinGlobalThis uint8 = iota
	builtinGlobalUndefined
	builtinGlobalNaN
	builtinGlobalInfinity
	builtinGlobalFirstFamily
)

// builtinGlobalSpecs lists all standard global properties in canonical creation order.
// Intl is last so it can be enabled conditionally when package intl is imported.
var builtinGlobalSpecs = [...]BuiltinGlobalSpec{
	builtinGlobalThis:      {Name: "globalThis", Flags: FlagsHidden},
	builtinGlobalUndefined: {Name: "undefined", Flags: 0},
	builtinGlobalNaN:       {Name: "NaN", Flags: 0},
	builtinGlobalInfinity:  {Name: "Infinity", Flags: 0},

	{Name: "Object", Flags: FlagsHidden, Family: FamilyObject},
	{Name: "Function", Flags: FlagsHidden, Family: FamilyFunction},
	{Name: "Error", Flags: FlagsHidden, Family: FamilyError},
	{Name: "TypeError", Flags: FlagsHidden, Family: FamilyError},
	{Name: "RangeError", Flags: FlagsHidden, Family: FamilyError},
	{Name: "ReferenceError", Flags: FlagsHidden, Family: FamilyError},
	{Name: "SyntaxError", Flags: FlagsHidden, Family: FamilyError},
	{Name: "EvalError", Flags: FlagsHidden, Family: FamilyError},
	{Name: "URIError", Flags: FlagsHidden, Family: FamilyError},
	{Name: "AggregateError", Flags: FlagsHidden, Family: FamilyError},
	{Name: "SuppressedError", Flags: FlagsHidden, Family: FamilyError},
	{Name: "Array", Flags: FlagsHidden, Family: FamilyArray},
	{Name: "String", Flags: FlagsHidden, Family: FamilyString},
	{Name: "RegExp", Flags: FlagsHidden, Family: FamilyRegExp},
	{Name: "Number", Flags: FlagsHidden, Family: FamilyNumber},
	{Name: "Boolean", Flags: FlagsHidden, Family: FamilyBoolean},
	{Name: "Symbol", Flags: FlagsHidden, Family: FamilySymbol},
	{Name: "BigInt", Flags: FlagsHidden, Family: FamilyBigInt},
	{Name: "Math", Flags: FlagsHidden, Family: FamilyMath},
	{Name: "Iterator", Flags: FlagsHidden, Family: FamilyIterators},
	{Name: "JSON", Flags: FlagsHidden, Family: FamilyJSON},
	{Name: "Reflect", Flags: FlagsHidden, Family: FamilyReflect},
	{Name: "Proxy", Flags: FlagsHidden, Family: FamilyProxy},
	{Name: "Map", Flags: FlagsHidden, Family: FamilyMap},
	{Name: "Set", Flags: FlagsHidden, Family: FamilySet},
	{Name: "WeakMap", Flags: FlagsHidden, Family: FamilyWeakMap},
	{Name: "WeakSet", Flags: FlagsHidden, Family: FamilyWeakSet},
	{Name: "WeakRef", Flags: FlagsHidden, Family: FamilyWeakRef},
	{Name: "FinalizationRegistry", Flags: FlagsHidden, Family: FamilyFinalizationRegistry},
	{Name: "Date", Flags: FlagsHidden, Family: FamilyDate},
	{Name: "Temporal", Flags: FlagsHidden, Family: FamilyTemporal},
	{Name: "ShadowRealm", Flags: FlagsHidden, Family: FamilyShadowRealm},
	{Name: "Promise", Flags: FlagsHidden, Family: FamilyPromise},
	{Name: "DisposableStack", Flags: FlagsHidden, Family: FamilyDisposableStacks},
	{Name: "AsyncDisposableStack", Flags: FlagsHidden, Family: FamilyDisposableStacks},
	{Name: "ArrayBuffer", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "SharedArrayBuffer", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "Int8Array", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "Uint8Array", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "Uint8ClampedArray", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "Int16Array", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "Uint16Array", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "Int32Array", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "Uint32Array", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "Float16Array", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "Float32Array", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "Float64Array", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "BigInt64Array", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "BigUint64Array", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "DataView", Flags: FlagsHidden, Family: FamilyBinary},
	{Name: "Atomics", Flags: FlagsHidden, Family: FamilyAtomics},
	{Name: "eval", Flags: FlagsHidden, Family: FamilyGlobalFunctions},
	{Name: "isNaN", Flags: FlagsHidden, Family: FamilyGlobalFunctions},
	{Name: "isFinite", Flags: FlagsHidden, Family: FamilyGlobalFunctions},
	{Name: "parseFloat", Flags: FlagsHidden, Family: FamilyParseFunctions},
	{Name: "parseInt", Flags: FlagsHidden, Family: FamilyParseFunctions},
	{Name: "decodeURI", Flags: FlagsHidden, Family: FamilyGlobalFunctions},
	{Name: "decodeURIComponent", Flags: FlagsHidden, Family: FamilyGlobalFunctions},
	{Name: "encodeURI", Flags: FlagsHidden, Family: FamilyGlobalFunctions},
	{Name: "encodeURIComponent", Flags: FlagsHidden, Family: FamilyGlobalFunctions},
	{Name: "escape", Flags: FlagsHidden, Family: FamilyGlobalFunctions},
	{Name: "unescape", Flags: FlagsHidden, Family: FamilyGlobalFunctions},
	{Name: "Intl", Flags: FlagsHidden, Family: FamilyIntl},
}

const (
	_ = -uint(len(builtinGlobalSpecs) / 129) // must fit in [2]uint64
)

var (
	builtinGlobalByName    map[wtf8.String]uint8
	builtinGlobalsMaskBase [2]uint64
	builtinGlobalsMaskIntl [2]uint64
)

func init() {
	builtinGlobalByName = make(map[wtf8.String]uint8, len(builtinGlobalSpecs))
	for i, spec := range builtinGlobalSpecs {
		builtinGlobalByName[spec.Name] = uint8(i)
		bit := uint64(1) << (uint(i) & 63)
		builtinGlobalsMaskIntl[i>>6] |= bit
		if spec.Family != FamilyIntl {
			builtinGlobalsMaskBase[i>>6] |= bit
		}
	}
}

// EnableLazyGlobals marks all standard built-in globals of r as unmaterialized.
func (r *RealmPart) EnableLazyGlobals(includeIntl bool) {
	mask := builtinGlobalsMaskBase
	if includeIntl {
		mask = builtinGlobalsMaskIntl
	}
	r.pendingGlobals = mask
	r.canonicalGlobals = mask
}

// HasPendingGlobals reports whether r has any unmaterialized built-in global properties.
func (r *RealmPart) HasPendingGlobals() bool {
	return r.pendingGlobals[0]|r.pendingGlobals[1] != 0
}

// HasCanonicalGlobals reports whether r tracks canonical built-in ordering for OwnKeys(Global).
func (r *RealmPart) HasCanonicalGlobals() bool {
	return r.canonicalGlobals[0]|r.canonicalGlobals[1] != 0
}

// PendingBuiltinGlobal reports whether key names an unmaterialized built-in global of r.
func (r *RealmPart) PendingBuiltinGlobal(key *Object) (BuiltinGlobalSpec, uint8, bool) {
	if key == nil || key.Kind != KindString {
		return BuiltinGlobalSpec{}, 0, false
	}
	return r.pendingBuiltinGlobalName(key.Text())
}

func (r *RealmPart) pendingBuiltinGlobalName(name wtf8.String) (BuiltinGlobalSpec, uint8, bool) {
	if r.pendingGlobals[0]|r.pendingGlobals[1] == 0 {
		return BuiltinGlobalSpec{}, 0, false
	}
	id, ok := builtinGlobalByName[name]
	if !ok || r.pendingGlobals[id>>6]&(1<<(id&63)) == 0 {
		return BuiltinGlobalSpec{}, 0, false
	}
	return builtinGlobalSpecs[id], id, true
}

// IsCanonicalBuiltinGlobal reports whether key currently occupies its canonical built-in position.
func (r *RealmPart) IsCanonicalBuiltinGlobal(key *Object) bool {
	if r.canonicalGlobals[0]|r.canonicalGlobals[1] == 0 || key == nil || key.Kind != KindString {
		return false
	}
	id, ok := builtinGlobalByName[key.Text()]
	return ok && r.canonicalGlobals[id>>6]&(1<<(id&63)) != 0
}

// ClearPendingGlobal marks built-in global id as no longer pending in r.
func (r *RealmPart) ClearPendingGlobal(id uint8) {
	r.pendingGlobals[id>>6] &^= 1 << (id & 63)
}

// ClearCanonicalGlobalID removes id from r's pending and canonical built-in global sets.
func (r *RealmPart) ClearCanonicalGlobalID(id uint8) {
	bit := uint64(1) << (id & 63)
	r.pendingGlobals[id>>6] &^= bit
	r.canonicalGlobals[id>>6] &^= bit
}

// ClearCanonicalGlobal removes key from r's canonical built-in global set if present.
func (r *RealmPart) ClearCanonicalGlobal(key *Object) {
	if r.canonicalGlobals[0]|r.canonicalGlobals[1] == 0 || key == nil || key.Kind != KindString {
		return
	}
	if id, ok := builtinGlobalByName[key.Text()]; ok {
		r.canonicalGlobals[id>>6] &^= 1 << (id & 63)
	}
}

// BuiltinGlobalInitialValue returns the initial slot value for built-in global id:
// the concrete value for globalThis/undefined/NaN/Infinity, or a PendingGlobal marker otherwise.
func (r *RealmPart) BuiltinGlobalInitialValue(id uint8) Value {
	switch id {
	case builtinGlobalThis:
		return ObjectValue(r.GlobalThis)
	case builtinGlobalUndefined:
		return Undefined
	case builtinGlobalNaN:
		return Number(math.NaN())
	case builtinGlobalInfinity:
		return Number(math.Inf(1))
	default:
		return PendingGlobal(builtinGlobalSpecs[id].Family)
	}
}

// MaterializePendingGlobalSlot creates the own slot for pending built-in global id on r.Global.
func (r *RealmPart) MaterializePendingGlobalSlot(id uint8, key *Object) (Prop, Value) {
	r.ClearPendingGlobal(id)
	spec := builtinGlobalSpecs[id]
	val := r.BuiltinGlobalInitialValue(id)
	r.Add(r.Global, key, val, spec.Flags)
	p, _ := r.Global.shape.Lookup(key)
	return p, val
}

// FlushPendingGlobals adds slots for all remaining unmaterialized built-in globals on r.Global.
func (r *RealmPart) FlushPendingGlobals() {
	if !r.HasPendingGlobals() {
		return
	}
	for id, spec := range builtinGlobalSpecs {
		if r.pendingGlobals[id>>6]&(1<<(uint(id)&63)) == 0 {
			continue
		}
		r.MaterializePendingGlobalSlot(uint8(id), r.Intern(spec.Name))
	}
}

// AppendCanonicalGlobalKeys appends the interned keys of all still-present canonical built-in
// globals of r in canonical order.
func (r *RealmPart) AppendCanonicalGlobalKeys(keys []PropKey) []PropKey {
	for id, spec := range builtinGlobalSpecs {
		if r.canonicalGlobals[id>>6]&(1<<(uint(id)&63)) == 0 {
			continue
		}
		keys = append(keys, NamedKey(r.Intern(spec.Name)))
	}
	return keys
}

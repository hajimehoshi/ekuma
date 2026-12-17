// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package storage holds the values, objects, shapes, inline caches, and strings of JavaScript,
// along with operations on them that run no script or host code.
//
// Key invariants:
//   - [Value] is a two-word uncomparable struct on 64-bit platforms. Its zero value is undefined;
//     numbers, signed 64-bit BigInts, and packed short strings are stored inline without extra
//     per-value allocations.
//   - [Object] keeps a compact header with a hidden class ([Shape]), a non-nil tail pointer
//     (sharing a read-only zero or template tail until mutated), and dense packed int32, packed
//     float64, or general element storage.
//   - Strings use WTF-8 and support exclusive append, reversed prepend, and deque builders that
//     freeze on aliasing or sealing.
//   - Packages above internal/engine may access only the exported members listed in
//     internal/archtest/testdata/storagemembers.txt (enforced by TestStorageBorder).
package storage

import (
	"math"

	"github.com/hajimehoshi/ekuma/internal/shortstrings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

type Kind uint8

const (
	KindUndefined Kind = iota
	kindNumber
	KindNull
	KindFalse
	KindTrue
	KindString
	KindSymbol
	KindBigInt

	// KindHole is the content of an array element that does not exist. It never reaches JavaScript.
	KindHole

	// KindAccessor is the content of the slot of an accessor property. It never reaches JavaScript.
	KindAccessor

	// kindHTMLDDA is an object with the [[IsHTMLDDA]] internal slot (B.3.6).
	// It comes before KindObject, so that a check for KindObject or above excludes it.
	kindHTMLDDA
	KindObject
	KindArray
	kindFunction

	// kindCount is the number of kinds.
	kindCount
)

// Every kind from kindFirstObject on is an object in the JavaScript sense.
const kindFirstObject = kindHTMLDDA

// Value is a JavaScript value. The zero value is undefined.
// Values cannot be compared with ==; use [IsStrictlyEqual], [SameValue], or [SameValueZero].
type Value struct {
	// _ makes [Value] uncomparable.
	_ [0]func()

	n float64

	// o is nil for undefined, numberObject for the number n, bigInt64Object for the BigInt
	// whose two's complement bits n holds, and the object for anything else.
	// Every string of at most shortstrings.MaxBytes bytes holds its bytes in n.
	// Its object carries the byte length and, unless all agents share the string, the realm,
	// and may also be an interned key.
	o *Object
}

var numberObject = &Object{kind: kindNumber, objectTail: &zeroTail}

var nullObject = &Object{kind: KindNull, objectTail: &zeroTail}

var falseObject = &Object{kind: KindFalse, objectTail: &zeroTail}

var trueObject = &Object{kind: KindTrue, objectTail: &zeroTail}

var holeObject = &Object{kind: KindHole, objectTail: &zeroTail}

// bigInt64Object is the o of every BigInt that fits in an int64. Every other BigInt is an
// object of its own, so each BigInt has exactly one representation.
var bigInt64Object = &Object{kind: KindBigInt, objectTail: &zeroTail}

// Undefined is the value undefined.
var Undefined Value

// Null is the value null.
var Null = Value{o: nullObject}

// False is the value false.
var False = Value{o: falseObject}

// True is the value true.
var True = Value{o: trueObject}

var Hole = Value{o: holeObject}

// NewMarker returns a new value with the internal state state that never reaches JavaScript.
func NewMarker(state any) *Object {
	return (&PropertyObject{
		kind: KindHole,
		ext:  state,
	}).init()
}

// Number returns the number n as a value.
func Number(n float64) Value {
	return Value{
		n: n,
		o: numberObject,
	}
}

// BigIntFromInt64 returns the BigInt i.
func BigIntFromInt64(i int64) Value {
	return Value{
		n: math.Float64frombits(uint64(i)),
		o: bigInt64Object,
	}
}

// Bool returns the boolean b as a value.
func Bool(b bool) Value {
	o := falseObject
	if b {
		o = trueObject
	}
	return Value{o: o}
}

// ObjectValue returns o as a value.
func ObjectValue(o *Object) Value {
	v := Value{
		o: o,
	}
	if v.IsShortString() {
		if ValidateExec && o.flags&objReversed != 0 {
			panic("storage: short string must not be reversed")
		}
		v.n = math.Float64frombits(shortstrings.Pack(o.RawString()))
	}
	return v
}

// RawObjectValue returns o as a value. o must not be a short string.
func RawObjectValue(o *Object) Value {
	v := Value{
		o: o,
	}
	if ValidateExec && v.IsShortString() {
		panic("storage: RawObjectValue on a short string")
	}
	return v
}

// RawObject returns the underlying object pointer of v, or nil for undefined.
func (v Value) RawObject() *Object {
	return v.o
}

// SameBits reports whether a and b have the same representation.
func SameBits(a, b Value) bool {
	return a.o == b.o && SamePayload(a, b)
}

// SamePayload compares the payloads of two values with the same raw object.
func SamePayload(a, b Value) bool {
	return math.Float64bits(a.n) == math.Float64bits(b.n)
}

// Object returns the JavaScript object that v is, or nil if v is not an object.
func (v Value) Object() *Object {
	if v.o != nil && v.o.kind >= kindFirstObject {
		return v.o
	}
	return nil
}

// Symbol returns the symbol that v is, or nil if v is not a symbol.
func (v Value) Symbol() *Object {
	if v.o != nil && v.o.kind == KindSymbol {
		return v.o
	}
	return nil
}

// Number returns the number v. v must be a number.
func (v Value) Number() float64 {
	return v.n
}

// IsNumber reports whether v is a number.
func (v Value) IsNumber() bool {
	return v.o.IsNumber()
}

// IsNumber reports whether o represents a number.
func (o *Object) IsNumber() bool {
	return o == numberObject
}

// IsUndefined reports whether v is undefined.
func (v Value) IsUndefined() bool {
	return v.o == nil
}

// IsNull reports whether v is null.
func (v Value) IsNull() bool {
	return v.o == nullObject
}

// IsBool reports whether v is a boolean.
func (v Value) IsBool() bool {
	return v.o == trueObject || v.o == falseObject
}

// IsString reports whether v is a string.
func (v Value) IsString() bool {
	return v.o != nil && v.o.kind == KindString
}

// IsSymbol reports whether v is a symbol.
func (v Value) IsSymbol() bool {
	return v.o != nil && v.o.kind == KindSymbol
}

// IsBigInt reports whether v is a BigInt.
func (v Value) IsBigInt() bool {
	return v.o != nil && v.o.kind == KindBigInt
}

// IsBigInt64 reports whether v is a BigInt that fits in an int64.
func (v Value) IsBigInt64() bool {
	return v.o == bigInt64Object
}

// BigInt64 returns the BigInt v as an int64, and reports whether v is a BigInt that fits in one.
func (v Value) BigInt64() (int64, bool) {
	if v.o != bigInt64Object {
		return 0, false
	}
	return int64(math.Float64bits(v.n)), true
}

// BigInt64Value returns the int64 of v. v must be an int64 BigInt.
func (v Value) BigInt64Value() int64 {
	if ValidateExec && v.o != bigInt64Object {
		panic("storage: BigInt64Value on a non-int64 BigInt")
	}
	return int64(math.Float64bits(v.n))
}

// IsObject reports whether v is an object, which includes functions and arrays.
func (v Value) IsObject() bool {
	return v.o != nil && v.o.kind >= kindFirstObject
}

// IsNullish reports whether v is undefined or null.
func (v Value) IsNullish() bool {
	return v.o == nil || v.o == nullObject
}

func (v Value) IsHTMLDDA() bool {
	return v.o != nil && v.o.kind == kindHTMLDDA
}

func (v Value) IsHole() bool {
	return v.o == holeObject
}

// IsCallable implements IsCallable.
func (v Value) IsCallable() bool {
	return v.o != nil && v.o.fn != nil
}

// ToBoolean implements ToBoolean.
func ToBoolean(v Value) bool {
	o := v.o
	if o == nil {
		return false
	}
	if o == numberObject {
		return v.n != 0 && v.n == v.n
	}
	switch o.kind {
	case KindNull, KindFalse, kindHTMLDDA:
		return false
	case KindString:
		return len(o.RawString()) != 0
	case KindBigInt:
		// Zero fits in an int64.
		return o != bigInt64Object || math.Float64bits(v.n) != 0
	}
	return true
}

// The results of the typeof operator.
const (
	typeofUndefined = iota
	typeofNumber
	typeofBoolean
	typeofString
	typeofSymbol
	typeofBigInt
	typeofFunction
	typeofObject
	typeofCount
)

// typeOf returns the typeof constant of the result of the typeof operator for v.
func typeOf(v Value) int {
	o := v.o
	if o == nil {
		return typeofUndefined
	}
	if o == numberObject {
		return typeofNumber
	}
	switch o.kind {
	case kindHTMLDDA:
		return typeofUndefined
	case KindFalse, KindTrue:
		return typeofBoolean
	case KindString:
		return typeofString
	case KindSymbol:
		return typeofSymbol
	case KindBigInt:
		return typeofBigInt
	}
	if o.fn != nil {
		return typeofFunction
	}
	return typeofObject
}

func (sp *Space) TypeofValue(v Value) Value {
	return sharedStrings.typeofs[typeOf(v)]
}

// MaxArrayIndex is the largest array index, 2**32 - 2.
const MaxArrayIndex = 1<<32 - 2

// NumberIndex returns the array index that the number n stands for as a property key.
func NumberIndex(n float64) (uint32, bool) {
	i := uint32(n)
	return i, float64(i) == n && i <= MaxArrayIndex
}

// StringIndex returns the array index whose canonical string form is s.
func StringIndex(s wtf8.String) (uint32, bool) {
	if len(s) == 0 || len(s) > 10 || s[0] < '0' || s[0] > '9' || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	var n uint64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + uint64(c-'0')
	}
	if n > MaxArrayIndex {
		return 0, false
	}
	return uint32(n), true
}

// SetBigInt64 stores the BigInt i in the register r.
func SetBigInt64(r *Value, i int64) {
	// Over an int64 BigInt only n changes. Leaving the object pointer as it is needs no write
	// barrier while the garbage collector marks.
	r.n = math.Float64frombits(uint64(i))
	if r.o != bigInt64Object {
		r.o = bigInt64Object
	}
}

// SetNumber stores the number n in the register r.
func SetNumber(r *Value, n float64) {
	// Over a number only n changes. Leaving the object pointer as it is needs no write barrier
	// while the garbage collector marks.
	r.n = n
	if r.o != numberObject {
		r.o = numberObject
	}
}

// UpdateNumber replaces the number in v. v must already be a number.
func (v *Value) UpdateNumber(n float64) {
	if ValidateExec && v.o != numberObject {
		panic("storage: UpdateNumber on a non-number")
	}
	v.n = n
}

// SameValueSnapshot reports whether a and b hold the identical representation.
func SameValueSnapshot(a, b Value) bool {
	return a.o == b.o && math.Float64bits(a.n) == math.Float64bits(b.n)
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package quiet

import (
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// IsArrayPlain is IsArray of v when v is not a proxy. It reports false as ok for a proxy.
func (q Context) IsArrayPlain(v storage.Value) (is, ok bool) {
	o := v.RawObject()
	if o != nil && o.Class() == storage.ClassProxy {
		return false, false
	}
	return o != nil && o.Kind() == storage.KindArray, true
}

// ArrayCtorPlain reports whether creating the result of a method for the array o
// makes a plain array, because o is an array with the original constructor of the current realm.
func (q Context) ArrayCtorPlain(o *storage.Object) bool {
	return o.Kind() == storage.KindArray && q.Realm.ArrayCtorPlain(o)
}

// ArraySpeciesPlain reports whether ArraySpeciesCreate(o, n) makes a plain ordinary Array
// without running JavaScript, either because o is not an Array and not a Proxy, or because o is
// an Array with the original constructor of the current realm.
func (q Context) ArraySpeciesPlain(o *storage.Object) bool {
	if o.Class() == storage.ClassProxy {
		return false
	}
	if o.Kind() != storage.KindArray {
		return true
	}
	return q.Realm.ArrayCtorPlain(o)
}

// ArraySpeciesCreatePlain returns a new array of the length n with the prototype
// %Array.prototype% when that is what ArraySpeciesCreate for o creates, because o is an array
// with the original constructor of the current realm. It reports false otherwise, and when n
// exceeds the largest array length.
func (q Context) ArraySpeciesCreatePlain(o *storage.Object, n int64) (*storage.Object, bool) {
	r := q.Realm
	if !q.ArrayCtorPlain(o) || n > storage.MaxArrayIndex+1 {
		return nil, false
	}
	return r.ArrayCreate(uint32(n), r.Intrinsic(storage.IntrinsicArrayPrototype)), true
}

// NewArrayOfLength returns a new array of the length n whose first elements are elems, which it
// may keep. n must not be less than len(elems).
func (q Context) NewArrayOfLength(elems []storage.Value, n uint32) *storage.Object {
	return q.Realm.NewArrayOfLength(elems, n)
}

// NewArrayBuilder returns a builder of an array with room for n elements.
func (q Context) NewArrayBuilder(n int) storage.ArrayBuilder {
	return q.Realm.NewArrayBuilder(n)
}

// NewArrayCopy returns a new array with a copy of elems as its elements.
func (q Context) NewArrayCopy(elems []storage.Value) *storage.Object {
	return q.Realm.NewArrayCopy(elems)
}

// NewArrayCopyOfLength returns a new array of the length n whose first elements are a copy of
// elems. n must not be less than len(elems).
func (q Context) NewArrayCopyOfLength(elems []storage.Value, n uint32) *storage.Object {
	return q.Realm.NewArrayCopyOfLength(elems, n)
}

// AppendElement adds v at the end of the array o and returns the new length when it can do so directly.
func (q Context) AppendElement(o *storage.Object, v storage.Value) (uint32, bool) {
	return q.Realm.AppendElement(o, v)
}

// AppendElementAt adds v at index n of the array o when o has length n and accepts it directly.
func (q Context) AppendElementAt(o *storage.Object, n int64, v storage.Value) bool {
	if o.Kind() != storage.KindArray || int64(o.Length()) != n {
		return false
	}
	_, ok := q.Realm.AppendElement(o, v)
	return ok
}

// AppendElements adds vals at the end of the array o and returns the new length.
func (q Context) AppendElements(o *storage.Object, vals []storage.Value) (uint32, bool) {
	return q.Realm.AppendElements(o, vals)
}

// PrependElements adds vals at the start of the array o and returns the new length.
func (q Context) PrependElements(o *storage.Object, vals []storage.Value) (uint32, bool) {
	return q.Realm.PrependElements(o, vals)
}

// ShiftSparseElements removes the first element of a plain sparse array stored in a private
// shape, shifts its remaining sparse indices down by one, and returns the removed value. It
// reports false and leaves o unchanged when the general shift path is needed.
func (q Context) ShiftSparseElements(o *storage.Object) (storage.Value, bool) {
	return q.Realm.ShiftSparseElements(o)
}

// FillElements stores v as the elements of the array o from start up to end, as
// Array.prototype.fill does when the length of o is n. It reports whether it filled the range
// and whether the range exceeds the dense storage limit.
func (q Context) FillElements(o *storage.Object, n, start, end int64, v storage.Value) (filled, overflow bool) {
	return q.Realm.FillElements(o, n, start, end, v)
}

// AppendStringElements appends the code points of string v to the plain dense array o. It
// reports false without changing o when the elements of o might not fit in boxed storage then.
func (q Context) AppendStringElements(o *storage.Object, v storage.Value) bool {
	return q.Realm.AppendStringElements(o, v)
}

// CopyElementList copies the dense elements of o into dst when o has no holes.
func (q Context) CopyElementList(dst []storage.Value, o *storage.Object) ([]storage.Value, bool) {
	return q.Realm.CopyElementList(dst, o)
}

// SetDenseElements replaces all elements of the plain dense array o with vals followed by
// undefs undefined values when o is still a plain dense array whose length equals
// len(vals)+undefs. It reports false and leaves o unchanged otherwise.
func (q Context) SetDenseElements(o *storage.Object, vals []storage.Value, undefs int64) bool {
	return q.Realm.SetDenseElements(o, vals, undefs)
}

// CopyElementsWithin copies count elements of the array o from from to to, as
// Array.prototype.copyWithin does when the length of o is n. It reports false when it did nothing.
func (q Context) CopyElementsWithin(o *storage.Object, n, to, from, count int64) bool {
	return q.Realm.CopyElementsWithin(o, n, to, from, count)
}

// SearchArray returns the index of the first element of the Array v that equals target, or -1,
// comparing with SameValueZero when sameValueZero is set and with IsStrictlyEqual otherwise. It
// reports false when v is not an Array or reading one of its elements could run JavaScript.
func (q Context) SearchArray(v, target storage.Value, sameValueZero bool) (int64, bool) {
	o := v.RawObject()
	if o == nil || o.Kind() != storage.KindArray {
		return -1, false
	}
	n := int64(o.Length())
	found, next := q.SearchElements(o, 0, n, target, sameValueZero)
	if found < 0 && next < n {
		return -1, false
	}
	return found, true
}

// SearchArrayBackward returns the index of the last element of the Array v that equals target
// with IsStrictlyEqual, or -1. It reports false when v is not an Array or reading one of its
// elements could run JavaScript.
func (q Context) SearchArrayBackward(v, target storage.Value) (int64, bool) {
	o := v.RawObject()
	if o == nil || o.Kind() != storage.KindArray {
		return -1, false
	}
	n := int64(o.Length())
	if n == 0 {
		return -1, true
	}
	found, next := q.SearchElements(o, n-1, -1, target, false)
	if found < 0 && next >= 0 {
		return -1, false
	}
	return found, true
}

// SearchElements returns the first index of the elements of o from i toward end, which is
// excluded and may be below i, whose element equals target, comparing with SameValueZero when
// sameValueZero is set and with IsStrictlyEqual otherwise. It looks only at a run of elements
// that reading runs no JavaScript for, and returns -1 and the index after the run when the run
// has no such element.
func (q Context) SearchElements(o *storage.Object, i, end int64, target storage.Value, sameValueZero bool) (found, next int64) {
	return q.Realm.SearchElements(o, i, end, target, sameValueZero)
}

// FastResult is [storage.FastResult].
type FastResult = storage.FastResult

const (
	FastDeclined = storage.FastDeclined
	FastOK       = storage.FastOK
	FastOverflow = storage.FastOverflow
)

// JoinStrings joins an array of the given length with sep when sep is ASCII, the elements are
// ASCII strings or packed numbers, and the result fits in [storage.MaxStringLength] bytes. It
// returns [FastOverflow] when the result exceeds [storage.MaxStringLength] bytes.
func (q Context) JoinStrings(o *storage.Object, length int64, sep wtf8.String) (storage.Value, FastResult) {
	return q.Realm.JoinStrings(o, length, sep)
}

// JoinWouldOverflowFrom reports whether joining the remaining elements of the dense array o from
// start with sep, after written bytes have already been emitted, is guaranteed to exceed
// [storage.MaxStringLength] without observable side effects.
func (q Context) JoinWouldOverflowFrom(o *storage.Object, length, start, written int64, sep wtf8.String) bool {
	return q.Realm.JoinWouldOverflowFrom(o, length, start, written, sep)
}

// AppendPackedJSONNumbers appends the comma-separated JSON number representations of o to dst when
// o is a packed numeric array of length n. It returns [FastOverflow] when the result exceeds
// [storage.MaxStringLength] bytes.
func (q Context) AppendPackedJSONNumbers(dst []byte, o *storage.Object, n int64) ([]byte, FastResult) {
	return q.Realm.AppendPackedJSONNumbers(dst, o, n)
}

// ReverseElements reverses the order of the elements of the array o.
func (q Context) ReverseElements(o *storage.Object) bool {
	return q.Realm.ReverseElements(o)
}

// CopyArrayFromPlain returns a new array with a copy of the elements of o when o is a dense plain
// array whose iteration uses the original %Array.prototype.values% and %ArrayIteratorPrototype%.next.
func (q Context) CopyArrayFromPlain(o *storage.Object) (*storage.Object, bool) {
	if o.Kind() != storage.KindArray || !q.Realm.ArrayIterationPlain(o) {
		return nil, false
	}
	return q.Realm.NewArraySlice(o, 0)
}

// CopyElementRange returns a new array with the elements of the array o from start up to end,
// as Array.prototype.slice creates it. A range that ends before it starts is empty.
func (q Context) CopyElementRange(o *storage.Object, start, end int64) (*storage.Object, bool) {
	return q.Realm.CopyElementRange(o, start, end)
}

// CopyElementsReversed returns a new array with the elements of the array o in reverse order, as
// Array.prototype.toReversed creates it. It reports false when it did nothing.
func (q Context) CopyElementsReversed(o *storage.Object) (*storage.Object, bool) {
	return q.Realm.CopyElementsReversed(o)
}

// CopyElementsSpliced returns a new array with the elements of the array o, whose length is n,
// where items replace skip elements from start, as Array.prototype.toSpliced creates it. start and
// skip must be within the length. It reports false when it did nothing.
func (q Context) CopyElementsSpliced(o *storage.Object, n, start, skip int64, items []storage.Value) (*storage.Object, bool) {
	return q.Realm.CopyElementsSpliced(o, n, start, skip, items)
}

// SpliceElements replaces del elements of the array o from start on with items, and returns
// the removed elements as a new array, as Array.prototype.splice creates it.
// length is the length of o that start and del were checked against.
func (q Context) SpliceElements(o *storage.Object, length, start, del int64, items []storage.Value) (*storage.Object, bool) {
	return q.Realm.SpliceElements(o, length, start, del, items)
}

// AppendElementsOf adds the elements of src at the end of the array dst. It does so when dst has
// the length n and as many elements, any of which can be holes, has the prototype
// %Array.prototype% and no other property, and accepts changes to its elements and its length,
// when src is an array with an own data property at every index below its length, and when the
// new length is at most [storage.MaxArrayIndex]+1. It reports false and leaves dst as it is
// otherwise.
func (q Context) AppendElementsOf(dst *storage.Object, n int64, src *storage.Object) bool {
	return q.Realm.AppendElementsOf(dst, n, src)
}

// SkipHoles returns an index j with i <= j <= end such that neither o nor its prototypes have a
// property with an integer index from i to j-1. It returns i when that is not known without running
// JavaScript, and an index below the greatest one when that is far from i.
func (q Context) SkipHoles(o *storage.Object, i, end int64) int64 {
	return q.Realm.SkipHoles(o, i, end)
}

// SkipHolesBackward returns an index j with end <= j <= i such that neither o nor its prototypes
// have a property with an integer index from j+1 to i. It returns i when that is not known without
// running JavaScript, and an index above the least one when that is far from i.
func (q Context) SkipHolesBackward(o *storage.Object, i, end int64) int64 {
	return q.Realm.SkipHolesBackward(o, i, end)
}

// PlainDenseArray returns the object and element count of v when v is a plain dense array whose
// iteration uses the original %Array.prototype.values% and %ArrayIteratorPrototype%.next.
func (q Context) PlainDenseArray(v storage.Value) (*storage.Object, int, bool) {
	o := v.RawObject()
	if o == nil || o.Kind() != storage.KindArray || !q.Realm.ArrayIterationPlain(o) || !o.ElementsPlain() {
		return nil, 0, false
	}
	return o, o.ElemCount(), true
}

// StoreTypedArrayNumbers stores the leading elements of src from 0 up to n that are numbers
// reading which runs no JavaScript into the non-BigInt typed array t from the element offset on,
// as far as they reach, and returns how many it stored.
func (q Context) StoreTypedArrayNumbers(t *storage.TypedArray, offset int, src *storage.Object, n int) int {
	return q.Realm.StoreTypedArrayNumbers(t, offset, src, n)
}

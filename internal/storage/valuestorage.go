// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"math"
	"slices"
	"unsafe"
)

// Packed numeric elements share the slice header of [objectTail.elems].
const (
	_ = -uint(unsafe.Sizeof([]float64(nil)) ^ unsafe.Sizeof([]Value(nil)))
	_ = -uint(unsafe.Alignof([]float64(nil)) ^ unsafe.Alignof([]Value(nil)))
	_ = -uint(unsafe.Sizeof([]int32(nil)) ^ unsafe.Sizeof([]Value(nil)))
	_ = -uint(unsafe.Alignof([]int32(nil)) ^ unsafe.Alignof([]Value(nil)))
	_ = -uint(unsafe.Sizeof(objectTail{}) ^ (6 * unsafe.Sizeof(uintptr(0))))
)

// Truncated returns the first n values of s, and clears the others.
func Truncated[T any](s []T, n int) []T {
	clear(s[n:])
	return s[:n]
}

// WithoutLast returns s without its last value, which it clears.
func WithoutLast[T any](s []T) []T {
	n := len(s) - 1
	var zero T
	s[n] = zero
	return s[:n]
}

// InitSlots makes storage the slots of an object that has none.
func (o *Object) InitSlots(storage []Value) {
	if ValidateExec && len(o.slots) != 0 {
		panic("storage: InitSlots on an object with slots")
	}
	o.slots = storage
}

// fillSlots copies vals to the slots of an object that has none.
func (o *Object) fillSlots(vals []Value) {
	if ValidateExec && len(o.slots) != 0 {
		panic("storage: fillSlots on an object with slots")
	}
	o.slots = append(o.slots[:0], vals...)
}

// AppendSlot appends v to the slots of o.
func (o *Object) AppendSlot(v Value) {
	old := o.slots
	o.slots = append(old, v)
	if cap(o.slots) != cap(old) {
		o.leaveSlots(old)
	}
}

// ReserveSlots gives the slots of o room for n more values.
func (o *Object) ReserveSlots(n int) {
	if old := o.slots; cap(old)-len(old) < n {
		o.slots = slices.Grow(old, n)
		o.leaveSlots(old)
	}
}

// leaveSlots clears old, storage that the slots of o have moved out of, when it stays reachable.
func (o *Object) leaveSlots(old []Value) {
	// Inline caches point into the slots of global objects and of prototypes.
	if o.Pinned&(PinnedSlots|PinnedGlobalSlots) != 0 || o.flags&ObjIsProto != 0 {
		clear(old)
	}
	o.Pinned &^= PinnedSlots
}

// leaveElems clears old, storage that the elements of o have moved out of, when it is pinned and
// so stays reachable. Shared storage stays as it is, and the new elements of o are its own.
func (o *Object) leaveElems(old []Value) {
	if o.Pinned&PinnedElems != 0 {
		clear(old)
	}
	// The elements of o are no longer shared, if they were.
	o.Pinned &^= PinnedElems | SharedElems
}

// ownElems gives o elements of its own in place of shared ones, so that they can be changed in
// place.
func (o *Object) ownElems() {
	o.ensureUnpacked()
	if o.Pinned&SharedElems != 0 {
		o.copySharedElems()
	}
}

// copySharedElems is ownElems for an object with shared elements. It stays out of line so that
// ownElems can be inlined.
//
//go:noinline
func (o *Object) copySharedElems() {
	o.elems = slices.Clone(o.elems)
	o.Pinned &^= SharedElems
}

// replaceSlots makes slots, which holds the values that remain, the slots of o.
func (o *Object) replaceSlots(slots []Value) {
	o.leaveSlots(o.slots)
	o.slots = slots
}

// detachSlots moves the first n slots of o to new storage with room for room values, and returns
// the old storage with all the slots. The caller must call leaveSlots with it after reading the
// others.
func (o *Object) detachSlots(n, room int) []Value {
	old := o.slots
	o.slots = append(make([]Value, 0, room), old[:n]...)
	return old
}

// truncateSlots removes the slots beyond the first n.
func (o *Object) truncateSlots(n int) {
	o.slots = Truncated(o.slots, n)
}

// removeSlot removes the slot i, moving the later ones down.
func (o *Object) removeSlot(i int) {
	n := len(o.slots) - 1
	copy(o.slots[i:], o.slots[i+1:])
	o.slots[n] = Value{}
	o.slots = o.slots[:n]
}

const (
	packElemsThreshold = MaxInlineObjectValues

	// packedIntThreshold is the length above which all-int32 packed numeric arrays compact to []int32.
	packedIntThreshold = 128

	// Limit the number of buffer allocations when growing to MaxPresizedElems.
	packedGrowthThreshold = 256
)

func isInt32Val(x float64) (int32, bool) {
	iv := int32(x)
	return iv, float64(iv) == x && (iv != 0 || math.Float64bits(x) == 0)
}

func newPackedNums(n int) []float64 {
	if n <= 2*packElemsThreshold {
		return make([]float64, n, 2*packElemsThreshold)
	}
	return make([]float64, n)
}

func (o *Object) isPacked() bool {
	return o.Pinned&PackedMask != 0
}

func (o *Object) isPackedNums() bool {
	return o.Pinned&PackedNums != 0
}

func (o *Object) isPackedInts() bool {
	return o.Pinned&PackedInts != 0
}

// nums returns the packed float64 elements stored in the slice header of [objectTail.elems].
// The caller must ensure [Object.isPackedNums] is true or set [PackedNums] immediately after.
func (o *Object) nums() *[]float64 {
	return (*[]float64)(unsafe.Pointer(&o.elems))
}

// ints returns the packed int32 elements stored in the slice header of [objectTail.elems].
// The caller must ensure [Object.isPackedInts] is true or set [PackedInts] immediately after.
func (o *Object) ints() *[]int32 {
	return (*[]int32)(unsafe.Pointer(&o.elems))
}

func (o *Object) packNums(nums []float64) {
	if ValidateExec && o.isPacked() {
		panic("storage: packNums on a packed array")
	}
	o.replaceElems(nil)
	*o.nums() = nums
	o.Pinned |= PackedNums
}

func (o *Object) packInts(ints []int32) {
	if ValidateExec && o.isPacked() {
		panic("storage: packInts on a packed array")
	}
	o.replaceElems(nil)
	*o.ints() = ints
	o.Pinned |= PackedInts
}

//go:noinline
func (o *Object) widenIntsToNums() {
	ints := *o.ints()
	nums := make([]float64, len(ints), max(cap(ints), len(ints)))
	for i, v := range ints {
		nums[i] = float64(v)
	}
	o.clearShiftedElems()
	*o.nums() = nums
	o.Pinned = o.Pinned&^PackedInts | PackedNums
}

// setElems makes elems the elements of o, which may not have a tail of its own yet.
func (o *Object) setElems(elems []Value) {
	o.ownTail().elems = elems
}

// InitElems makes storage the elements of an object that has none.
func (o *Object) InitElems(storage []Value) {
	if ValidateExec && (o.isPacked() || len(o.elems) != 0) {
		panic("storage: InitElems on an object with elements")
	}
	o.setElems(storage)
}

// ReserveElems gives the elements of o room for n more elements.
func (o *Object) ReserveElems(n int) {
	if o.isPacked() {
		o.unpackNums(n)
	}
	if cap(o.elems)-len(o.elems) < n {
		o.moveElems(n)
	}
}

// moveElems moves the elements of o to new storage with room for n more elements.
// It stays out of line so that ReserveElems can be inlined.
//
//go:noinline
func (o *Object) moveElems(n int) {
	elems := o.elems
	if cap(elems) == 0 {
		o.setElems(make([]Value, 0, max(n, MinElems)))
		return
	}
	o.elems = slices.Grow(elems, n)
	o.leaveElems(elems)
}

// AppendElem appends v to the elements of o.
func (o *Object) AppendElem(v Value) {
	o.touchProtoElems()
	if o.isPacked() {
		if v.O == NumberObject {
			o.appendNum(v.N)
			return
		}
		o.unpackNums(1)
	}
	elems := o.elems
	// Keep small arrays in their inline storage until they need a new allocation.
	if len(elems) == cap(elems) && len(elems) == packElemsThreshold && v.O == NumberObject && o.tryPackNums(v.N) {
		return
	}
	if cap(elems) == 0 {
		// An object without elements may not have a tail of its own.
		initCap := MinElems
		if o.Kind == KindObject {
			initCap = 12
		}
		o.setElems(make([]Value, 0, initCap))
		elems = o.elems
	}
	o.elems = append(elems, v)
	if cap(o.elems) != cap(elems) {
		o.leaveElems(elems)
	}
}

func (o *Object) appendNum(v float64) {
	if o.isPackedInts() {
		if iv, ok := isInt32Val(v); ok {
			p := o.ints()
			ints := *p
			n := len(ints)
			if n == cap(ints) {
				switch {
				case n >= PollChunk:
					*p = appendPolled(&o.shape.Space.Poller, ints, []int32{iv})
					return
				case n >= packedGrowthThreshold && n < MaxPresizedElems:
					grown := make([]int32, n, min(2*n, MaxPresizedElems))
					copy(grown, ints)
					ints = grown
				}
			}
			*p = append(ints, iv)
			return
		}
		o.widenIntsToNums()
	}
	p := o.nums()
	nums := *p
	n := len(nums)
	if n == cap(nums) {
		if n == packedIntThreshold {
			if iv, ok := isInt32Val(v); ok {
				allInt := true
				for _, x := range nums {
					if _, ok := isInt32Val(x); !ok {
						allInt = false
						break
					}
				}
				if allInt {
					ints := make([]int32, n+1, 2*n)
					for i, x := range nums {
						ints[i] = int32(x)
					}
					ints[n] = iv
					*o.ints() = ints
					o.Pinned = o.Pinned&^PackedNums | PackedInts
					return
				}
			}
		}
		switch {
		case n >= PollChunk:
			*p = appendPolled(&o.shape.Space.Poller, nums, []float64{v})
			return
		case n >= packedGrowthThreshold && n < MaxPresizedElems:
			grown := make([]float64, n, min(2*n, MaxPresizedElems))
			copy(grown, nums)
			nums = grown
		}
	}
	*p = append(nums, v)
}

// tryPackNums replaces a full buffer with room for one more numeric element.
func (o *Object) tryPackNums(v float64) bool {
	elems := o.elems
	n := len(elems)
	if o.Kind != KindArray || o.flags != 0 || o.Pinned&SharedElems != 0 || n != packElemsThreshold {
		return false
	}
	for _, e := range elems {
		if e.O != NumberObject {
			return false
		}
	}
	nums := make([]float64, n+1, 2*n)
	for i, e := range elems {
		nums[i] = e.N
	}
	nums[n] = v
	o.packNums(nums)
	return true
}

func allNumeric(p *Poller, vals []Value) bool {
	for i, v := range vals {
		if v.O != NumberObject {
			return false
		}
		if i%PollInterval == PollInterval-1 {
			p.Poll()
		}
	}
	return true
}

func writeNums(p *Poller, dst []float64, vals []Value) {
	for i, v := range vals {
		if i > 0 && i%PollInterval == 0 {
			p.Poll()
		}
		dst[i] = v.N
	}
}

// appendNumericValues appends numeric values to an array, packing its own numeric elements on growth.
func (o *Object) appendNumericValues(p *Poller, vals []Value) bool {
	if o.isPacked() {
		if !allNumeric(p, vals) {
			return false
		}
		if o.isPackedInts() {
			o.widenIntsToNums()
		}
		np := o.nums()
		nums := *np
		n, newLen := len(nums), len(nums)+len(vals)
		if newLen > cap(nums) {
			room := cap(nums)
			grown := make([]float64, newLen, max(newLen, min(2*room, MaxPresizedElems), room+room/4))
			CopyPolled(p, grown, nums)
			nums = grown
		}
		nums = nums[:newLen]
		writeNums(p, nums[n:], vals)
		*np = nums
		return true
	}
	elems := o.elems
	n := len(elems) + len(vals)
	if n <= max(cap(elems), packElemsThreshold) || o.flags != 0 || o.Pinned&SharedElems != 0 ||
		!allNumeric(p, vals) || !allNumeric(p, elems) {
		return false
	}
	nums := newPackedNums(n)
	writeNums(p, nums, elems)
	writeNums(p, nums[len(elems):], vals)
	o.packNums(nums)
	return true
}

func (o *Object) ensureUnpacked() {
	if o.isPacked() {
		o.unpackNums(0)
	}
}

//go:noinline
func (o *Object) unpackNums(extra int) {
	if o.isPackedInts() {
		ints := *o.ints()
		n := len(ints)
		room := max(cap(ints), MinElems)
		if room-n < extra {
			room = max(n+extra, room+room/4)
		}
		elems := make([]Value, n, room)
		boxInts(&o.shape.Space.Poller, elems, ints)
		o.Pinned &^= PackedInts
		o.setElems(elems)
		o.clearShiftedElems()
		return
	}
	nums := *o.nums()
	n := len(nums)
	room := max(cap(nums), MinElems)
	if room-n < extra {
		room = max(n+extra, room+room/4)
	}
	elems := make([]Value, n, room)
	boxNums(&o.shape.Space.Poller, elems, nums)
	// Overwrite the shared slice header with the boxed elements so the old float64 storage is released.
	o.Pinned &^= PackedNums
	o.setElems(elems)
	o.clearShiftedElems()
}

func boxNums(p *Poller, dst []Value, nums []float64) {
	for i, n := range nums {
		if i > 0 && i%PollInterval == 0 {
			p.Poll()
		}
		dst[i] = Number(n)
	}
}

func boxInts(p *Poller, dst []Value, ints []int32) {
	for i, n := range ints {
		if i > 0 && i%PollInterval == 0 {
			p.Poll()
		}
		dst[i] = Number(float64(n))
	}
}

// ElemsStorage returns the number of values that the storage of the elements of o has room
// for, counting those before the elements that removing the first elements left unused.
func (o *Object) ElemsStorage() int {
	n := o.ElemRoom()
	if m := o.Meta(); m != nil && m.shiftedCap == n {
		n += m.shiftedElems
	}
	return n
}

// elemsOversized reports whether the elements of o use less than a quarter of their storage
// and the storage is larger than minShrinkElems.
func (o *Object) elemsOversized() bool {
	return ElemsStorageOversized(o.ElemCount(), o.ElemsStorage())
}

// ElemsStorageOversized reports whether count elements leave too much storage unused.
func ElemsStorageOversized(count, room int) bool {
	return room > minShrinkElems && count < room/4
}

// reallocElems moves the elements of o to new storage with room for as many elements again.
func (p *Poller) reallocElems(o *Object) {
	if o.isPackedInts() {
		ip := o.ints()
		old := *ip
		n := len(old)
		ints := make([]int32, n, max(2*n, MinElems))
		CopyPolled(p, ints, old)
		*ip = ints
		o.clearShiftedElems()
		return
	}
	if o.isPackedNums() {
		np := o.nums()
		old := *np
		n := len(old)
		nums := make([]float64, n, max(2*n, MinElems))
		CopyPolled(p, nums, old)
		*np = nums
		o.clearShiftedElems()
		return
	}
	elems := make([]Value, len(o.elems), max(2*len(o.elems), MinElems))
	CopyPolled(p, elems, o.elems)
	o.replaceElems(elems)
}

// MoveElemsTo moves the elements of o to new storage with room for room elements in all.
func (o *Object) MoveElemsTo(room int) {
	if o.isPackedInts() {
		ip := o.ints()
		old := *ip
		ints := make([]int32, len(old), room)
		copy(ints, old)
		*ip = ints
		o.clearShiftedElems()
		return
	}
	if o.isPackedNums() {
		np := o.nums()
		old := *np
		nums := make([]float64, len(old), room)
		copy(nums, old)
		*np = nums
		o.clearShiftedElems()
		return
	}
	elems := make([]Value, len(o.elems), room)
	copy(elems, o.elems)
	o.replaceElems(elems)
}

// replaceElems makes elems, which holds the values that remain, the elements of o.
func (o *Object) replaceElems(elems []Value) {
	if ValidateExec && o.isPacked() {
		panic("storage: replaceElems on a packed array")
	}
	o.leaveElems(o.elems)
	o.setElems(elems)
	o.clearShiftedElems()
}

func (o *Object) clearShiftedElems() {
	if m := o.Meta(); m != nil {
		m.shiftedElems, m.shiftedCap = 0, 0
	}
}

// clearLeft clears *v, a value that the storage of the elements keeps after a removal, unless *v
// is a number.
func clearLeft(v *Value) {
	// A number left in the storage keeps nothing alive.
	if v.O != NumberObject {
		*v = Value{}
	}
}

// shiftElem removes the first element without moving the others. The storage keeps its size: see
// elemsOversized.
func (o *Object) shiftElem() {
	o.recordShift(cap(o.elems))
	o.elems[0] = Value{}
	o.elems = o.elems[1:]
}

func (o *Object) recordShift(room int) {
	m := o.ensureMeta()
	if m.shiftedCap != room {
		m.shiftedElems = 0
	}
	m.shiftedElems++
	m.shiftedCap = room - 1
}

// clipElems keeps the storage after the elements out of reach of later growth.
func (o *Object) clipElems() {
	old := o.ElemRoom()
	if o.isPackedInts() {
		ip := o.ints()
		*ip = slices.Clip(*ip)
	} else if o.isPackedNums() {
		np := o.nums()
		*np = slices.Clip(*np)
	} else if old != 0 {
		// An object without elements may share zeroTail.
		o.elems = slices.Clip(o.elems)
	}
	m := o.Meta()
	switch {
	case m == nil:
	case m.shiftedCap == old:
		m.shiftedCap = o.ElemRoom()
	default:
		m.shiftedElems, m.shiftedCap = 0, 0
	}
}

// pushElem appends v to the elements, which must have room for it.
func (o *Object) pushElem(v Value) {
	n := len(o.elems)
	o.elems = o.elems[:n+1]
	o.elems[n] = v
}

// removeLastElem removes the last of elems, the elements of o, which are its own. The storage
// keeps its size: see elemsOversized.
func (o *Object) removeLastElem(elems []Value) {
	if ValidateExec && (len(elems) != len(o.elems) || &elems[0] != &o.elems[0] || o.Pinned&SharedElems != 0) {
		panic("storage: removeLastElem with elements that are not the object's own")
	}
	n := len(elems) - 1
	clearLeft(&elems[n])
	// Reslicing the field itself stores only the length.
	o.elems = o.elems[:n]
}

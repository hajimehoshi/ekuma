// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

// Raw gives access to the property storage of an object without the checks of the property
// operations. Only the interpreter loop uses it.
type Raw struct {
	o *Object
}

// Raw returns the raw access to o.
func (o *Object) Raw() Raw {
	return Raw{o: o}
}

// ElemsShared reports whether the elements are shared with other arrays, so that storing one
// needs the property operations.
func (r Raw) ElemsShared() bool {
	return r.o.Pinned&SharedElems != 0
}

// ElemCount returns the number of boxed elements.
func (r Raw) ElemCount() int {
	if r.o.Pinned&PackedMask != 0 {
		return 0
	}
	return len(r.o.elems)
}

// ElemRoom returns the capacity of the boxed elements.
func (r Raw) ElemRoom() int {
	if r.o.Pinned&PackedMask != 0 {
		return 0
	}
	return cap(r.o.elems)
}

// Elem returns the element i, which can be a hole.
func (r Raw) Elem(i int) Value {
	if ValidateExec && r.o.Pinned&PackedMask != 0 {
		panic("storage: reading boxed element on a packed array")
	}
	return r.o.elems[i]
}

// ElemRef returns a pointer to the boxed element i.
func (r Raw) ElemRef(i int) *Value {
	if ValidateExec && r.o.Pinned&PackedMask != 0 {
		panic("storage: referencing boxed element on a packed array")
	}
	return &r.o.elems[i]
}

// SetElem makes v the element i.
func (r Raw) SetElem(i int, v Value) {
	if ValidateExec && r.o.Pinned&PackedMask != 0 {
		panic("storage: writing boxed element on a packed array")
	}
	r.o.elems[i] = v
}

// ExtendElems makes the first n values of the storage of the elements the elements. The storage
// must have room for them, and the caller must store each new element before reading it.
func (r Raw) ExtendElems(n int) {
	if ValidateExec && r.o.Pinned&PackedMask != 0 {
		panic("storage: extending boxed storage on a packed array")
	}
	r.o.elems = r.o.elems[:n]
}

// IsPacked reports whether the object holds packed numeric elements (float64 or int32).
func (r Raw) IsPacked() bool {
	return r.o.Pinned&PackedMask != 0
}

// IsPackedNums reports whether the object holds packed float64 elements.
func (r Raw) IsPackedNums() bool {
	return r.o.Pinned&PackedNums != 0
}

// IsPackedInts reports whether the object holds packed int32 elements.
func (r Raw) IsPackedInts() bool {
	return r.o.Pinned&PackedInts != 0
}

// NumCount returns the number of packed numeric elements.
func (r Raw) NumCount() int {
	if r.o.Pinned&PackedMask == 0 {
		return 0
	}
	return len(r.o.elems)
}

// NumRoom returns the capacity of the packed numeric elements.
func (r Raw) NumRoom() int {
	if r.o.Pinned&PackedMask == 0 {
		return 0
	}
	return cap(r.o.elems)
}

// Nums returns the packed float64 elements, which the caller must not change.
func (r Raw) Nums() []float64 {
	if r.o.Pinned&PackedNums == 0 {
		return nil
	}
	return *r.o.nums()
}

// SetNum sets the packed float64 element at i.
func (r Raw) SetNum(i int, n float64) {
	if ValidateExec && r.o.Pinned&PackedNums == 0 {
		panic("storage: writing packed element on a boxed array")
	}
	(*r.o.nums())[i] = n
}

// ExtendNums sets the number of packed float64 elements within their existing capacity.
func (r Raw) ExtendNums(n int) {
	if ValidateExec && r.o.Pinned&PackedNums == 0 {
		panic("storage: extending packed storage on a boxed array")
	}
	p := r.o.nums()
	*p = (*p)[:n]
}

// Ints returns the packed int32 elements, which the caller must not change.
func (r Raw) Ints() []int32 {
	if r.o.Pinned&PackedInts == 0 {
		return nil
	}
	return *r.o.ints()
}

// Int returns the packed int32 element at i.
func (r Raw) Int(i int) int32 {
	if ValidateExec && r.o.Pinned&PackedInts == 0 {
		panic("storage: reading packed int element on a non-int array")
	}
	return (*r.o.ints())[i]
}

// SetInt sets the packed int32 element at i.
func (r Raw) SetInt(i int, v int32) {
	if ValidateExec && r.o.Pinned&PackedInts == 0 {
		panic("storage: writing packed int element on a non-int array")
	}
	(*r.o.ints())[i] = v
}

// ExtendInts sets the number of packed int32 elements within their existing capacity.
func (r Raw) ExtendInts(n int) {
	if ValidateExec && r.o.Pinned&PackedInts == 0 {
		panic("storage: extending packed int storage on a non-int array")
	}
	p := r.o.ints()
	*p = (*p)[:n]
}

// SlotCount returns the number of slots.
func (r Raw) SlotCount() int {
	return len(r.o.slots)
}

// SlotRoom returns how many slots the storage of the slots has room for.
func (r Raw) SlotRoom() int {
	return cap(r.o.slots)
}

// Slot returns the value of the slot i.
func (r Raw) Slot(i int) Value {
	return r.o.slots[i]
}

// SlotRef returns a pointer to the slot i, which the caller must not store to.
func (r Raw) SlotRef(i int) *Value {
	return &r.o.slots[i]
}

// SetSlot makes v the value of the slot i.
func (r Raw) SetSlot(i int, v Value) {
	r.o.slots[i] = v
}

// ExtendSlots makes the first n values of the storage of the slots the slots. The storage must
// have room for them.
func (r Raw) ExtendSlots(n int) {
	r.o.slots = r.o.slots[:n]
}

// StringBuf returns the underlying append-only buffer of a tail or reversed-head builder string, or nil.
func (r Raw) StringBuf() *StringBuf {
	return (*StringBuf)(r.o.stringBuilder())
}

// SetBufLen updates the byte length of an exclusive ASCII builder string without a write barrier.
func (r Raw) SetBufLen(n int) {
	if ValidateExec && (r.o.Kind != KindString || r.o.flags&(ObjExclusive|ObjInterned|ObjASCIIKnown|ObjASCII) != ObjExclusive|ObjASCIIKnown|ObjASCII || r.o.length != 0) {
		panic("storage: SetBufLen on a string that is not an exclusive ASCII builder")
	}
	r.o.setBufLen(n)
}

// SetShape makes s the shape.
func (r Raw) SetShape(s *Shape) {
	r.o.shape = s
}

// SetFlags makes flags the flags.
func (r Raw) SetFlags(flags uint8) {
	r.o.flags = flags
}

// SetLength makes n the length of an array.
func (r Raw) SetLength(n uint32) {
	r.o.length = n
}

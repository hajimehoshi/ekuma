// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func TestNullableObjectTail(t *testing.T) {
	r := &heap.RealmPart{
		Space: &heap.Space{},
	}
	heap.SpaceInitPrimitiveShapes(r.Space)
	heap.RealmInitCorePrototypes(r, heap.Native{})

	// Plain objects start with nil objectTail and report zero elements / nil ext / nil fn.
	obj := heap.NewObject(heap.RealmObjectShape(r))
	if !heap.ObjectTailIsNilForTest(obj) {
		t.Error("new plain object has non-nil objectTail")
	}
	if n := heap.ObjectElemCount(obj); n != 0 {
		t.Errorf("ObjectElemCount(plain) = %d, want 0", n)
	}
	if n := heap.ObjectElemRoom(obj); n != 0 {
		t.Errorf("ObjectElemRoom(plain) = %d, want 0", n)
	}
	if n := heap.ObjectBoxedElemCount(obj); n != 0 {
		t.Errorf("ObjectBoxedElemCount(plain) = %d, want 0", n)
	}
	if heap.ObjectHasBoxedElem(obj, 0) {
		t.Error("ObjectHasBoxedElem(plain, 0) = true, want false")
	}
	if ext := heap.ObjectExtState(obj); ext != nil {
		t.Errorf("ObjectExtState(plain) = %v, want nil", ext)
	}
	if fn := heap.ObjectFn(obj); fn != nil {
		t.Errorf("ObjectFn(plain) = %v, want nil", fn)
	}
	if heap.RawObjectValue(obj).IsCallable() {
		t.Error("plain object reported IsCallable() = true")
	}

	// Setting nil ext state on a nil-tail object does not allocate a tail.
	heap.ObjectSetExtState(obj, nil)
	if !heap.ObjectTailIsNilForTest(obj) {
		t.Error("ObjectSetExtState(plain, nil) allocated objectTail")
	}

	// Appending an element allocates an own tail cleanly.
	if !heap.ObjectAppendElem(obj, heap.Number(42)) {
		t.Fatal("ObjectAppendElem failed")
	}
	if heap.ObjectTailIsNilForTest(obj) {
		t.Error("plain object still has nil objectTail after ObjectAppendElem")
	}
	if got, ok := heap.ObjectElementAt(obj, 0); !ok || !got.IsNumber() || got.Number() != 42 {
		t.Errorf("ObjectElementAt(0) = (%v, %t), want (42, true)", got, ok)
	}
	if !heap.ObjectHasBoxedElem(obj, 0) {
		t.Error("ObjectHasBoxedElem(obj, 0) = false, want true")
	}
	if heap.ObjectHasBoxedElem(obj, 1) {
		t.Error("ObjectHasBoxedElem(obj, 1) = true, want false")
	}

	// Setting non-nil ext state allocates an own tail cleanly.
	obj2 := heap.NewObject(heap.RealmObjectShape(r))
	heap.ObjectSetExtState(obj2, "tag")
	if heap.ObjectTailIsNilForTest(obj2) {
		t.Error("plain object still has nil objectTail after ObjectSetExtState")
	}
	if ext := heap.ObjectExtState(obj2); ext != "tag" {
		t.Errorf("ObjectExtState = %v, want \"tag\"", ext)
	}

	// Strings start with nil objectTail and transition on metadata / cached key writes.
	str := r.NewString("hello world long string")
	strObj := heap.ValueRawObject(str)
	if !heap.ObjectTailIsNilForTest(strObj) {
		t.Error("plain ASCII string has non-nil objectTail")
	}
	if _, ok := heap.ObjectCachedKey(strObj); ok {
		t.Error("fresh string reported cached key")
	}
	key := r.Intern("hello world long string")
	heap.ObjectSetExtState(strObj, key)
	if heap.ObjectTailIsNilForTest(strObj) {
		t.Error("string still has nil objectTail after caching key")
	}
	if got, ok := heap.ObjectCachedKey(strObj); !ok || got != key {
		t.Errorf("ObjectCachedKey = (%v, %t), want (%v, true)", got, ok, key)
	}

	// Arrays always have a non-nil objectTail.
	arr := heap.NewArray(heap.RealmArrayShape(r), []heap.Value{heap.Number(1)})
	if heap.ObjectTailIsNilForTest(arr) {
		t.Error("array has nil objectTail")
	}
	if !heap.ObjectHasBoxedElem(arr, 0) {
		t.Error("ObjectHasBoxedElem(boxed array, 0) = false, want true")
	}
	nums := make([]heap.Value, 32)
	for i := range nums {
		nums[i] = heap.Number(float64(i))
	}
	packedArr := r.NewArray(nums)
	if !heap.ObjectHasPackedElements(packedArr) {
		t.Fatal("r.NewArray(nums) did not produce a packed array")
	}
	if heap.ObjectHasBoxedElem(packedArr, 0) {
		t.Error("ObjectHasBoxedElem(packed array, 0) = true, want false")
	}
}

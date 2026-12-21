// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"math"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func TestObjectWithNumsLayout(t *testing.T) {
	objSize, storageOff, boxedSizes, numSizes := heap.ObjectWithNumsLayoutForTest()
	if storageOff < objSize {
		t.Errorf("numSlotsOffset = %d, want >= sizeof(Object) (%d)", storageOff, objSize)
	}
	for i := range 4 {
		n := uintptr(i + 1)
		wantMin := storageOff + n*8
		if numSizes[i] < wantMin {
			t.Errorf("sizeof(objectWithNums[[%d]float64]) = %d, want >= %d", n, numSizes[i], wantMin)
		}
		if numSizes[i] >= boxedSizes[i] {
			t.Errorf("sizeof(objectWithNums[[%d]float64]) = %d, want < sizeof(objectWith[[%d]Value]) (%d)", n, numSizes[i], n, boxedSizes[i])
		}
	}
	t.Logf("Object=%dB storageOff=%dB boxed=%v num=%v", objSize, storageOff, boxedSizes, numSizes)
}

func TestObjectWithNumsLifecycle(t *testing.T) {
	r := &heap.RealmPart{
		Space: &heap.Space{},
	}
	heap.SpaceInitPrimitiveShapes(r.Space)
	heap.RealmInitCorePrototypes(r, heap.Native{})

	k0 := r.Intern("x")
	k1 := r.Intern("y")
	k2 := r.Intern("z")
	k3 := r.Intern("w")
	k4 := r.Intern("extra")

	root := heap.RealmObjectShape(r)
	s1 := root.With(r.Intern("a1"), heap.FlagsData)
	s2 := root.With(r.Intern("b1"), heap.FlagsData).With(r.Intern("b2"), heap.FlagsData)
	s3 := root.With(r.Intern("c1"), heap.FlagsData).With(r.Intern("c2"), heap.FlagsData).With(r.Intern("c3"), heap.FlagsData)
	s4 := root.With(k0, heap.FlagsData).With(k1, heap.FlagsData).With(k2, heap.FlagsData).With(k3, heap.FlagsData)

	// 1..4 all-numeric literals allocate packed numeric objects with nil objectTail.
	shapes := []*heap.Shape{s1, s2, s3, s4}
	vals := []heap.Value{
		heap.Number(1.5),
		heap.Number(math.Copysign(0, -1)),
		heap.Number(math.NaN()),
		heap.Number(42),
	}
	for i, s := range shapes {
		o := heap.NewObjectLit(s, vals[:i+1])
		if !heap.ObjectHasPackedNumSlots(o) {
			t.Errorf("NewObjectLit(%d numeric fields): ObjectHasPackedNumSlots = false, want true", i+1)
		}
		if !heap.ObjectTailIsNilForTest(o) {
			t.Errorf("NewObjectLit(%d numeric fields): expected nil objectTail", i+1)
		}
		if got := heap.ObjectSlotCount(o); got != i+1 {
			t.Errorf("ObjectSlotCount = %d, want %d", got, i+1)
		}
		if got := heap.ObjectSlotRoom(o); got != 0 {
			t.Errorf("ObjectSlotRoom(packed) = %d, want 0", got)
		}
	}

	// Non-numeric literal stays boxed.
	mixed := heap.NewObjectLit(s2, []heap.Value{heap.Number(1), r.NewString("hi")})
	if heap.ObjectHasPackedNumSlots(mixed) {
		t.Error("mixed NewObjectLit unexpectedly used packed numeric slots")
	}

	// Read/write, NaN/-0 preservation, and PropCache IC hit/miss.
	o := heap.NewObjectLit(s4, vals)
	var cache heap.PropCache
	pY, ok := heap.ObjectShape(o).Lookup(k1)
	if !ok {
		t.Fatal("missing key y")
	}
	vY, _, _ := heap.RealmReadNamedSlot(r, o, o, pY, &cache)
	if !vY.IsNumber() || math.Float64bits(vY.Number()) != math.Float64bits(math.Copysign(0, -1)) {
		t.Errorf("read y = %v (bits=%x), want -0", vY, math.Float64bits(vY.Number()))
	}
	if cache.Kind() != heap.CacheOwnNum || cache.Shape() != heap.ObjectShape(o) {
		t.Errorf("cache after read = (%v, %v), want (CacheOwnNum, %v)", cache.Kind(), cache.Shape(), heap.ObjectShape(o))
	}

	// Overwriting with another number stays packed.
	if !heap.ObjectStoreData(o, pY, heap.Number(99.25)) {
		t.Fatal("ObjectStoreData(y, 99.25) failed")
	}
	if !heap.ObjectHasPackedNumSlots(o) {
		t.Error("numeric overwrite unpacked objectWithNums")
	}
	if got := heap.ObjectSlot(o, int(pY.Slot())); !got.IsNumber() || got.Number() != 99.25 {
		t.Errorf("slot y = %v, want 99.25", got)
	}

	// Cloning preserves packed numeric storage.
	cloned, ok := heap.RealmCloneOrdinaryObject(r, o)
	if !ok {
		t.Fatal("RealmCloneOrdinaryObject failed")
	}
	if !heap.ObjectHasPackedNumSlots(cloned) {
		t.Error("cloned numeric object did not preserve packed numeric slots")
	}
	if got := heap.ObjectSlot(cloned, 2); !got.IsNumber() || !math.IsNaN(got.Number()) {
		t.Errorf("cloned slot z = %v, want NaN", got)
	}

	// RealmPlainEnumerableOwn reads values without unpacking.
	enumVals, ok := heap.RealmPlainEnumerableOwn(r, o, false)
	if !ok || len(enumVals) != 4 {
		t.Fatalf("RealmPlainEnumerableOwn = (len %d, %t), want (4, true)", len(enumVals), ok)
	}
	if !heap.ObjectHasPackedNumSlots(o) {
		t.Error("RealmPlainEnumerableOwn unpacked objectWithNums")
	}
	if !enumVals[0].IsNumber() || enumVals[0].Number() != 1.5 || !enumVals[1].IsNumber() || enumVals[1].Number() != 99.25 {
		t.Errorf("enumVals[0..1] = (%v, %v), want (1.5, 99.25)", enumVals[0], enumVals[1])
	}

	// Non-number writes (string, object, undefined) cleanly unpack and preserve NaN/-0.
	for _, tc := range []struct {
		name string
		val  heap.Value
	}{
		{
			name: "string",
			val:  r.NewString("hello"),
		},
		{
			name: "object",
			val:  heap.RawObjectValue(heap.NewObject(heap.RealmObjectShape(r))),
		},
		{
			name: "undefined",
			val:  heap.Undefined,
		},
	} {
		obj := heap.NewObjectLit(s4, []heap.Value{
			heap.Number(math.Copysign(0, -1)),
			heap.Number(math.NaN()),
			heap.Number(7),
			heap.Number(8),
		})
		p2, _ := heap.ObjectShape(obj).Lookup(k2)
		if !heap.ObjectStoreData(obj, p2, tc.val) {
			t.Fatalf("%s: ObjectStoreData failed", tc.name)
		}
		if heap.ObjectHasPackedNumSlots(obj) {
			t.Errorf("%s: still packed after non-number write", tc.name)
		}
		v0 := heap.ObjectSlot(obj, 0)
		if !v0.IsNumber() || math.Float64bits(v0.Number()) != math.Float64bits(math.Copysign(0, -1)) {
			t.Errorf("%s: -0 not preserved after unpack: %v", tc.name, v0)
		}
		v1 := heap.ObjectSlot(obj, 1)
		if !v1.IsNumber() || !math.IsNaN(v1.Number()) {
			t.Errorf("%s: NaN not preserved after unpack: %v", tc.name, v1)
		}
		if got := heap.ObjectSlot(obj, 2); !heap.SameValue(nil, got, tc.val) {
			t.Errorf("%s: slot 2 = %v, want %v", tc.name, got, tc.val)
		}
	}

	// Growth past 4 slots unpacks cleanly.
	grown := heap.NewObjectLit(s4, vals)
	heap.SpaceAdd(r.Space, grown, k4, heap.Number(5), heap.FlagsData)
	if heap.ObjectHasPackedNumSlots(grown) {
		t.Error("still packed after adding 5th property")
	}
	if got := heap.ObjectSlotCount(grown); got != 5 {
		t.Errorf("slot count after 5th property = %d, want 5", got)
	}
	if got := heap.ObjectSlot(grown, 4); !got.IsNumber() || got.Number() != 5 {
		t.Errorf("slot 4 = %v, want 5", got)
	}

	// Property deletion unpacks cleanly and removes the property.
	delObj := heap.NewObjectLit(s4, vals)
	heap.SpaceRemove(r.Space, delObj, k1)
	if heap.ObjectHasPackedNumSlots(delObj) {
		t.Error("still packed after deleting property")
	}
	if _, ok := heap.ObjectShape(delObj).Lookup(k1); ok {
		t.Error("deleted property y still present")
	}
	if p, ok := heap.ObjectShape(delObj).Lookup(k2); !ok || !math.IsNaN(heap.ObjectSlotValue(delObj, p).Number()) {
		t.Error("property z not preserved after deleting y")
	}
}

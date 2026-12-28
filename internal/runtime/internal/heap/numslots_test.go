// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"math"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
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
		if got := heap.ObjectFastSlotRoom(o); got != 0 {
			t.Errorf("ObjectFastSlotRoom(packed) = %d, want 0", got)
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
	if e := cache.EntryAt(heap.ObjectShape(o), heap.SpaceProtoEpoch(r.Space)); e == nil || e.Kind() != heap.CacheOwnNum {
		t.Errorf("cache after read = %v, want CacheOwnNum for %v", e, heap.ObjectShape(o))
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

func TestCloneOrdinaryObjectFastPaths(t *testing.T) {
	r := &heap.RealmPart{
		Space: &heap.Space{},
	}
	heap.SpaceInitPrimitiveShapes(r.Space)
	heap.RealmInitCorePrototypes(r, heap.Native{})

	// Dynamically populated 1..4 all-numeric slots promote to packed numeric slots on clone.
	srcBoxed := heap.NewObject(heap.RealmObjectShape(r))
	heap.SpaceAdd(r.Space, srcBoxed, r.Intern("a"), heap.Number(math.Copysign(0, -1)), heap.FlagsData)
	heap.SpaceAdd(r.Space, srcBoxed, r.Intern("b"), heap.Number(math.NaN()), heap.FlagsData)
	clonedBoxed, ok := heap.RealmCloneOrdinaryObject(r, srcBoxed)
	if !ok {
		t.Fatal("RealmCloneOrdinaryObject(boxed numeric slots) returned false")
	}
	if !heap.ObjectHasPackedNumSlots(clonedBoxed) {
		t.Error("cloned 2-slot numeric object did not promote to packed numeric slots")
	}
	if v0 := heap.ObjectSlot(clonedBoxed, 0); !v0.IsNumber() || math.Float64bits(v0.Number()) != math.Float64bits(math.Copysign(0, -1)) {
		t.Errorf("cloned slot 0 = %v, want -0", v0)
	}
	if v1 := heap.ObjectSlot(clonedBoxed, 1); !v1.IsNumber() || !math.IsNaN(v1.Number()) {
		t.Errorf("cloned slot 1 = %v, want NaN", v1)
	}

	// Plain object with 10 named properties and 10 boxed numeric elements clones with packed elements.
	srcWithElems := heap.NewObject(heap.RealmObjectShape(r))
	for i := range 10 {
		k := r.Intern(wtf8.String("p" + string(rune('a'+i))))
		heap.SpaceAdd(r.Space, srcWithElems, k, heap.Number(float64(i+1)), heap.FlagsData)
	}
	for i := range 10 {
		v := float64(i)
		if i == 0 {
			v = math.Copysign(0, -1)
		} else if i == 9 {
			v = math.NaN()
		}
		heap.ObjectAppendElem(srcWithElems, heap.Number(v))
	}
	clonedElems, ok := heap.RealmCloneOrdinaryObject(r, srcWithElems)
	if !ok {
		t.Fatal("RealmCloneOrdinaryObject(10 slots + 10 numeric elems) returned false")
	}
	if !heap.ObjectHasPackedElements(clonedElems) {
		t.Error("cloned object with all-numeric elements did not pack elements")
	}
	if got := heap.ObjectElemCount(clonedElems); got != 10 {
		t.Fatalf("cloned ObjectElemCount = %d, want 10", got)
	}
	if v0, ok := heap.ObjectElementAt(clonedElems, 0); !ok || !v0.IsNumber() || math.Float64bits(v0.Number()) != math.Float64bits(math.Copysign(0, -1)) {
		t.Errorf("cloned elem 0 = (%v, %t), want (-0, true)", v0, ok)
	}
	if v9, ok := heap.ObjectElementAt(clonedElems, 9); !ok || !v9.IsNumber() || !math.IsNaN(v9.Number()) {
		t.Errorf("cloned elem 9 = (%v, %t), want (NaN, true)", v9, ok)
	}
	// Cloning an already-packed-elements object keeps packed elements and isolates mutations.
	clonedAgain, ok := heap.RealmCloneOrdinaryObject(r, clonedElems)
	if !ok {
		t.Fatal("RealmCloneOrdinaryObject(packed elems) returned false")
	}
	if !heap.ObjectHasPackedElements(clonedAgain) {
		t.Error("re-cloned packed-elements object did not stay packed")
	}
	// Mutating the first clone's elements (unpacking via string) and growing slots leaves the second clone intact.
	heap.ObjectStoreElement(clonedElems, 1, r.NewString("str"))
	if heap.ObjectHasPackedElements(clonedElems) {
		t.Error("expected clonedElems to unpack after writing string element")
	}
	if got, ok := heap.ObjectElementAt(clonedAgain, 1); !ok || !got.IsNumber() || got.Number() != 1 {
		t.Errorf("clonedAgain elem 1 mutated to (%v, %t), want (1, true)", got, ok)
	}
	heap.SpaceAdd(r.Space, clonedElems, r.Intern("extra"), heap.Number(99), heap.FlagsData)
	if got := heap.ObjectSlotCount(clonedElems); got != 11 {
		t.Errorf("clonedElems slot count after add = %d, want 11", got)
	}

	// Object with an undefined element (v.o == nil) must still clone cleanly as boxed elements.
	srcUndef := heap.NewObject(heap.RealmObjectShape(r))
	heap.SpaceAdd(r.Space, srcUndef, r.Intern("x"), heap.Number(1), heap.FlagsData)
	heap.ObjectAppendElem(srcUndef, heap.Number(0))
	heap.ObjectAppendElem(srcUndef, heap.Undefined)
	clonedUndef, ok := heap.RealmCloneOrdinaryObject(r, srcUndef)
	if !ok {
		t.Fatal("RealmCloneOrdinaryObject with undefined element returned false")
	}
	if heap.ObjectHasPackedElements(clonedUndef) {
		t.Error("cloned object with undefined element unexpectedly packed elements")
	}
	if v1, ok := heap.ObjectElementAt(clonedUndef, 1); !ok || !v1.IsUndefined() {
		t.Errorf("clonedUndef elem 1 = (%v, %t), want (undefined, true)", v1, ok)
	}

	// Object with a hole in elements must not take the fast clone path.
	srcHole := heap.NewObject(heap.RealmObjectShape(r))
	heap.SpaceAdd(r.Space, srcHole, r.Intern("x"), heap.Number(1), heap.FlagsData)
	heap.ObjectAppendElem(srcHole, heap.Number(0))
	heap.ObjectAppendElem(srcHole, heap.Hole)
	if _, ok := heap.RealmCloneOrdinaryObject(r, srcHole); ok {
		t.Error("RealmCloneOrdinaryObject with hole = true, want false")
	}
}

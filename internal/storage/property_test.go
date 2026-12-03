// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage

import (
	"strconv"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func newTestRealmPart() *RealmPart {
	sp := &Space{}
	r := &RealmPart{Space: sp}
	r.Shapes.Object = sp.NewShape(nil, r, OrdinaryRoot)
	r.Shapes.String = sp.NewShape(nil, r, PrimitiveStringRoot)
	return r
}

func makeMixedObject(r *RealmPart, nElems, nSlots int) *Object {
	o := (&PropertyObject{
		Kind:  KindObject,
		shape: r.Shapes.Object,
	}).Init()
	for range nElems {
		o.AppendElem(ObjectValue((&PropertyObject{Kind: KindObject, shape: r.Shapes.Object}).Init()))
	}
	for i := range nSlots {
		k := r.Intern(wtf8.String("p" + strconv.Itoa(i)))
		v := ObjectValue((&PropertyObject{Kind: KindObject, shape: r.Shapes.Object}).Init())
		o.shape = o.shape.With(k, FlagsData)
		o.AppendSlot(v)
	}
	return o
}

func assertAllZero(t *testing.T, label string, vals []Value) {
	t.Helper()
	for i, v := range vals {
		if v.O != nil || v.N != 0 {
			t.Fatalf("%s[%d] was not cleared after leaving shared backing array", label, i)
		}
	}
}

func TestSharedElemsSlotsPinnedOnCopy(t *testing.T) {
	r := newTestRealmPart()

	t.Run("CloneOrdinaryObject_large", func(t *testing.T) {
		src := makeMixedObject(r, 15, 15) // total = 30 > 24
		cloned, ok := r.CloneOrdinaryObject(src)
		if !ok {
			t.Fatal("CloneOrdinaryObject returned false")
		}
		if cloned.Pinned&(PinnedSlots|PinnedElems) != PinnedSlots|PinnedElems {
			t.Fatalf("Pinned = %#x, want PinnedSlots|PinnedElems set", cloned.Pinned)
		}
		oldSlots := cloned.slotsSlice()
		oldElems := cloned.elems
		// Growing slots must clear the abandoned slots half of the shared buffer.
		cloned.AppendSlot(Number(1))
		assertAllZero(t, "abandoned slots", oldSlots)
		// Growing elems must clear the abandoned elems half of the shared buffer.
		cloned.AppendElem(Number(2))
		assertAllZero(t, "abandoned elems", oldElems)
	})

	t.Run("TakeDataProperties_combined", func(t *testing.T) {
		src := makeMixedObject(r, 4, 8)
		dst := (&PropertyObject{
			Kind:  KindObject,
			shape: r.Shapes.Object,
		}).Init()
		if !dst.TakeDataProperties(src) {
			t.Fatal("TakeDataProperties returned false")
		}
		if dst.Pinned&(PinnedSlots|PinnedElems) != PinnedSlots|PinnedElems {
			t.Fatalf("Pinned = %#x, want PinnedSlots|PinnedElems set", dst.Pinned)
		}
		oldSlots := dst.slotsSlice()
		oldElems := dst.elems
		dst.AppendSlot(Number(1))
		assertAllZero(t, "abandoned slots", oldSlots)
		dst.AppendElem(Number(2))
		assertAllZero(t, "abandoned elems", oldElems)
	})
}

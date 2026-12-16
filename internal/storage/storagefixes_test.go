// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"strconv"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestMaterializeUsesOwnerRealm(t *testing.T) {
	realmA, realmB := storage.NewTestTwoRealms()
	fnB := storage.NewLazyNativeFuncForTest(realmB, "crossRealmFnName", 2)

	// Materialize fnB from realmA; shape transitions and shared strings must stay in realmB.
	realmA.Materialize(fnB)

	if got := storage.ShapeRealm(fnB); got != realmB {
		t.Errorf("ShapeRealm after Materialize from realmA = %p, want realmB (%p)", got, realmB)
	}
	if got := storage.InternedCountForTest(realmA); got != 0 {
		t.Errorf("realmA interned count = %d, want 0", got)
	}
}

func TestShrinkPrivateClearsPinnedOldSlots(t *testing.T) {
	r := storage.NewTestArrayRealm()
	o := storage.NewObject(r.ObjectShape())
	o.MakePrivate()

	n := storage.MinPrivateShrinkCap
	keys := make([]*storage.Object, n)
	for i := range n {
		k := r.Intern(wtf8.String("k" + strconv.Itoa(i)))
		keys[i] = k
		r.Add(o, k, storage.ObjectValue(storage.NewObject(r.ObjectShape())), storage.FlagsData)
	}

	oldBacking := storage.PinSlotsForTest(o)

	// Delete enough properties to trigger shrinkPrivate.
	for i := range n {
		r.DeletePlainNamed(o, keys[i])
	}

	for i, v := range oldBacking {
		if v.IsObject() {
			t.Errorf("oldBacking[%d] still holds object reference after shrinkPrivate", i)
			break
		}
	}
}

func TestSkipHolesAboveMaxArrayIndex(t *testing.T) {
	r := storage.NewTestArrayRealm()
	a := r.NewArray([]storage.Value{storage.Number(0)})
	// Make the array sparse with an index property at 0.
	r.ReplaceOwn(a, storage.IndexKey(0), storage.Number(1), storage.FlagEnumerable)
	if _, sparse := storage.ElemsLenAndSparseForTest(a); !sparse {
		t.Fatal("expected sparse array")
	}

	const aboveMax = int64(storage.MaxArrayIndex) + 1 // 2^32 - 1
	const wrapZero = int64(1) << 32                   // uint32(wrapZero) == 0

	if got := r.SkipHoles(a, wrapZero, wrapZero+10); got != wrapZero {
		t.Errorf("SkipHoles(i=1<<32) = %d, want %d", got, wrapZero)
	}
	if got := r.SkipHoles(a, aboveMax, aboveMax+10); got != aboveMax {
		t.Errorf("SkipHoles(i=MaxArrayIndex+1) = %d, want %d", got, aboveMax)
	}
	// Starting past index 0 with end > MaxArrayIndex+1 must stop at MaxArrayIndex+1.
	if got := r.SkipHoles(a, 1, wrapZero+10); got != aboveMax {
		t.Errorf("SkipHoles(1, 1<<32+10) = %d, want %d", got, aboveMax)
	}
}

func TestDefineMatchResultPropertiesRoomCheck(t *testing.T) {
	r := storage.NewTestArrayRealm()

	assertPanics := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s: expected panic, got none", name)
			}
		}()
		fn()
	}

	assertPanics("DefineMatchResultProperties with room=2", func() {
		a := r.NewArrayWithRoom(1, 2)
		r.DefineMatchResultProperties(a, storage.Number(0), storage.Undefined, storage.Undefined)
	})
	assertPanics("DefineMatchResultPropertiesWithIndices with room=3", func() {
		a := r.NewArrayWithRoom(1, 3)
		r.DefineMatchResultPropertiesWithIndices(a, storage.Number(0), storage.Undefined, storage.Undefined, storage.Undefined)
	})

	a3 := r.NewArrayWithRoom(1, 3)
	r.DefineMatchResultProperties(a3, storage.Number(0), storage.Undefined, storage.Undefined)
	if got := a3.SlotCount(); got != 3 {
		t.Errorf("DefineMatchResultProperties SlotCount = %d, want 3", got)
	}

	a4 := r.NewArrayWithRoom(1, 4)
	r.DefineMatchResultPropertiesWithIndices(a4, storage.Number(0), storage.Undefined, storage.Undefined, storage.Undefined)
	if got := a4.SlotCount(); got != 4 {
		t.Errorf("DefineMatchResultPropertiesWithIndices SlotCount = %d, want 4", got)
	}
}

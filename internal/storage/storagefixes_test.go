// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package storage_test

import (
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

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

func TestWeakTableClearsEmptyPrims(t *testing.T) {
	first, table := storage.NewWeakTable(), storage.NewWeakTable()
	kept := storage.ObjectValue(storage.NewObject(nil))
	first.Set(kept, storage.Number(0))
	table.Set(kept, storage.Number(1))
	// Grow weakPrims slots above minShrinkWeakPrimSlots (64) with temporary keys, let them be
	// collected, and trigger a non-shrinking rebuild (same GC epoch / recent insert) so slots
	// stay > 64 with only kept alive; deleting kept then empties weakPrims and clears t.prims.
	func() {
		temp := make([]storage.Value, 120)
		for i := range temp {
			temp[i] = storage.ObjectValue(storage.NewObject(nil))
			first.Set(temp[i], storage.Number(0))
			table.Set(temp[i], storage.Number(float64(i+2)))
		}
	}()
	for range 5 {
		runtime.GC()
		// Insert and delete a key to trigger rebuild while len(slots) > 64.
		k := storage.ObjectValue(storage.NewObject(nil))
		first.Set(k, storage.Number(0))
		table.Set(k, storage.Number(99))
		table.Delete(k)
	}
	if !table.Delete(kept) {
		t.Error("expected Delete(kept) to report true")
	}
	if _, ok := table.Get(kept); ok {
		t.Error("Get after emptying returned ok=true")
	}
	if table.Delete(kept) {
		t.Error("Delete after emptying returned true")
	}
	// Re-insert must work cleanly even after weakPrims was cleared.
	table.Set(kept, storage.Number(42))
	if v, ok := table.Get(kept); !ok || v.Number() != 42 {
		t.Errorf("Get(kept) after re-insert = (%v, %v), want (42, true)", v.Number(), ok)
	}
	runtime.KeepAlive(first)
}

func TestCurrentGCEpochAdvancesUnderConcurrentLoad(t *testing.T) {
	start := storage.CurrentGCEpoch()
	var stop atomic.Bool
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for !stop.Load() {
				_ = storage.CurrentGCEpoch()
				runtime.Gosched()
			}
		})
	}
	advanced := false
	for range 20 {
		runtime.GC()
		if storage.CurrentGCEpoch() != start {
			advanced = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	stop.Store(true)
	wg.Wait()
	if !advanced {
		t.Errorf("CurrentGCEpoch stayed frozen at %d under concurrent polling", start)
	}
}

func TestLargeStringTableCountSweepWithHighAddedBytes(t *testing.T) {
	r := storage.NewTestArrayRealm()
	pad := strings.Repeat("x", 100*1024)
	for i := range 200 {
		_ = r.Intern(wtf8.String(strconv.Itoa(i) + pad))
	}
	runtime.GC()
	// Insert more large strings; count-based sweep must still run even after addedBytes >= 4 MiB.
	for i := 200; i < 300; i++ {
		_ = r.Intern(wtf8.String(strconv.Itoa(i) + pad))
	}
	if got := storage.LargeInternedCountForTest(r); got > 150 {
		t.Errorf("LargeInternedCountForTest = %d, want <= 150 after count-based sweep", got)
	}
}

func TestSparseIndexCacheReleasedOnInvalidationAndSweepStale(t *testing.T) {
	t.Run("Invalidation", func(t *testing.T) {
		r := storage.NewTestArrayRealm()
		o := storage.NewObject(r.ObjectShape())
		o.MakePrivate()
		const n = 4200
		keys := make([]*storage.Object, n)
		for i := range n {
			k := r.Intern(wtf8.String(strconv.Itoa(i + 100000)))
			keys[i] = k
			r.Add(o, k, storage.Number(float64(i)), storage.FlagsData)
		}
		if got := len(storage.PopulateSparseIndexCacheForTest(o)); got != n {
			t.Fatalf("PopulateSparseIndexCacheForTest len = %d, want %d", got, n)
		}
		if storage.SparseIndexCacheCapForTest(r.Space) <= 4096 {
			t.Fatalf("expected sparse index cache cap > 4096, got %d", storage.SparseIndexCacheCapForTest(r.Space))
		}
		for i := range 20 {
			r.DeletePlainNamed(o, keys[i])
		}
		if got := storage.SparseIndexCacheCapForTest(r.Space); got != 0 {
			t.Errorf("SparseIndexCacheCapForTest after >16 removals = %d, want 0", got)
		}
	})

	t.Run("SweepStaleOnCollectedShape", func(t *testing.T) {
		r := storage.NewTestArrayRealm()
		func() {
			o := storage.NewObject(r.ObjectShape())
			o.MakePrivate()
			const n = 4200
			for i := range n {
				k := r.Intern(wtf8.String(strconv.Itoa(i + 200000)))
				r.Add(o, k, storage.Number(float64(i)), storage.FlagsData)
			}
			_ = storage.PopulateSparseIndexCacheForTest(o)
		}()
		for range 5 {
			runtime.GC()
			r.Space.SweepStale()
			if storage.SparseIndexCacheCapForTest(r.Space) == 0 {
				break
			}
		}
		if got := storage.SparseIndexCacheCapForTest(r.Space); got != 0 {
			t.Errorf("SparseIndexCacheCapForTest after GC + SweepStale = %d, want 0", got)
		}
	})
}

func TestCopyStringPreservesSliceBackingLen(t *testing.T) {
	realmA, realmB := storage.NewTestTwoRealms()
	big := realmA.NewString(wtf8.String(strings.Repeat("a", 8192)))
	// Substring of 4000 bytes (> 8192/4) creates a sliceText with backingLen=8192.
	mid := realmA.Substring(big, 0, 4000)
	if !storage.SharesStringBacking(big, mid) {
		t.Fatal("expected mid to share backing with big")
	}
	copied := realmB.CopyString(mid)
	// Taking a 1000-byte substring (<= 8192/4) in realmB must detach because backingLen=8192 was preserved.
	small := realmB.Substring(copied, 0, 1000)
	if storage.SharesStringBacking(big, small) {
		t.Error("small substring after CopyString still shares 8192-byte backing buffer")
	}
}

func TestLegacyRegExpStaticsCopyForeignString(t *testing.T) {
	realmA, realmB := storage.NewTestTwoRealms()
	foreign := realmA.NewString(wtf8.String(strings.Repeat("z", 100)))
	realmB.SetLegacyRegExpInput(foreign)
	if got := storage.ShapeRealm(realmB.LegacyRegExpInput().RawObject()); got != nil {
		t.Errorf("LegacyRegExpInput realm = %p, want nil", got)
	}
	realmB.UpdateLegacyRegExpStaticProperties2(foreign, 0, 10)
	str, _ := realmB.LegacyRegExpMatch()
	if got := storage.ShapeRealm(str.RawObject()); got != nil {
		t.Errorf("LegacyRegExpMatch subject realm = %p, want nil", got)
	}
}

func TestBuilderBackingLenDetach(t *testing.T) {
	r, _ := storage.NewTestTwoRealms()
	var sb strings.Builder
	sb.Grow(16384)
	sb.WriteString(strings.Repeat("a", 4100))
	built := r.NewStringBuilder(&sb, true)
	sub := r.Substring(built, 0, 1024)
	if storage.SharesStringBacking(built, sub) {
		t.Error("1024-byte substring of 4100-byte string built in 16384-byte builder still shares backing array")
	}
}

func TestElemsDataGCLivenessAndRelease(t *testing.T) {
	r := storage.NewTestArrayRealm()
	arr := r.NewArray(nil)
	var w0, w1 weak.Pointer[storage.Object]
	func() {
		o0 := storage.NewObject(r.ObjectShape())
		o1 := storage.NewObject(r.ObjectShape())
		w0 = weak.Make(o0)
		w1 = weak.Make(o1)
		arr.PushElement(storage.ObjectValue(o0))
		arr.PushElement(storage.ObjectValue(o1))
	}()
	for range 3 {
		runtime.GC()
	}
	if w0.Value() == nil || w1.Value() == nil {
		t.Fatalf("boxed array elements were prematurely collected: w0=%v w1=%v", w0.Value(), w1.Value())
	}
	r.TruncateElements(arr, 1)
	collected := false
	for range 10 {
		runtime.GC()
		if w1.Value() == nil {
			collected = true
			break
		}
	}
	if !collected {
		t.Error("truncated boxed array element was not collected")
	}
	if w0.Value() == nil {
		t.Error("retained boxed array element was collected")
	}
	runtime.KeepAlive(arr)
}

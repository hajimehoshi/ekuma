// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"errors"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestMaterializeUsesOwnerRealm(t *testing.T) {
	realmA, realmB := heap.NewTestTwoRealms()
	fnB := heap.NewLazyNativeFuncForTest(realmB, "crossRealmFnName", 2)

	// Materialize fnB from realmA; shape transitions and shared strings must stay in realmB.
	heap.RealmMaterialize(realmA, fnB)

	if got := heap.ShapeRealm(fnB); got != realmB {
		t.Errorf("ShapeRealm after Materialize from realmA = %p, want realmB (%p)", got, realmB)
	}
	if got := heap.InternedCountForTest(realmA); got != 0 {
		t.Errorf("realmA interned count = %d, want 0", got)
	}
}

func TestMaterializeLongNamePollInterrupt(t *testing.T) {
	for _, interned := range []bool{false, true} {
		name := "uninterned"
		if interned {
			name = "interned"
		}
		t.Run(name, func(t *testing.T) {
			r, _ := heap.NewTestTwoRealms()
			longName := wtf8.String(strings.Repeat("a", poll.Chunk+1))
			if interned {
				// Keep the interned string alive so lookupInterned hits the large table.
				k := r.Intern(longName)
				defer runtime.KeepAlive(k)
			}
			fn := heap.NewLazyNativeFuncForTest(r, longName, 1)
			shapeBefore := heap.ObjectShape(fn)

			cause := errors.New("materialize interrupted")
			heap.PollerSetInterruptCause(&r.Space.Poller, &cause)
			heap.PollerSetInterrupted(&r.Space.Poller, true)

			var gotSig *heap.InterruptSignal
			func() {
				defer func() {
					if rec := recover(); rec != nil {
						if sig, ok := rec.(*heap.InterruptSignal); ok {
							gotSig = sig
							return
						}
						panic(rec)
					}
				}()
				heap.RealmMaterialize(r, fn)
			}()

			if gotSig == nil || !errors.Is(gotSig.Cause, cause) {
				t.Fatalf("got interrupt signal %v, want cause %v", gotSig, cause)
			}
			if heap.ObjectFn(fn).IsMaterialized() {
				t.Error("function marked materialized after poll interrupt")
			}
			if heap.ObjectShape(fn) != shapeBefore {
				t.Error("function shape mutated after poll interrupt")
			}

			// Clear the interruption and verify materialization succeeds cleanly.
			heap.PollerSetInterrupted(&r.Space.Poller, false)
			heap.PollerClearRaised(&r.Space.Poller)
			heap.RealmMaterialize(r, fn)

			if !heap.ObjectFn(fn).IsMaterialized() {
				t.Error("function not materialized after retry")
			}
			nameVal, ok := heap.DiagnosticDataProperty(fn, r.Key(heap.KeyName))
			if !ok || !nameVal.IsString() || nameVal.String() != longName {
				t.Errorf("materialized name property mismatch (ok=%v, isString=%v)", ok, nameVal.IsString())
			}
		})
	}
}

func TestShrinkPrivateClearsPinnedOldSlots(t *testing.T) {
	r := heap.NewTestArrayRealm()
	o := heap.NewObject(heap.RealmObjectShape(r))
	heap.ObjectMakePrivate(o)

	n := heap.MinPrivateShrinkCap
	keys := make([]*heap.Object, n)
	for i := range n {
		k := r.Intern(wtf8.String("k" + strconv.Itoa(i)))
		keys[i] = k
		heap.SpaceAdd(r.Space, o, k, heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r))), heap.FlagsData)
	}

	oldBacking := heap.PinSlotsForTest(o)

	// Delete enough properties to trigger shrinkPrivate.
	for i := range n {
		heap.SpaceDeletePlainNamed(r.Space, o, keys[i])
	}

	for i, v := range oldBacking {
		if v.IsObject() {
			t.Errorf("oldBacking[%d] still holds object reference after shrinkPrivate", i)
			break
		}
	}
}

func TestSkipHolesAboveMaxArrayIndex(t *testing.T) {
	r := heap.NewTestArrayRealm()
	a := r.NewArray([]heap.Value{heap.Number(0)})
	// Make the array sparse with an index property at 0.
	heap.RealmReplaceOwn(r, a, heap.IndexKey(0), heap.Number(1), heap.FlagEnumerable)
	if _, sparse := heap.ElemsLenAndSparseForTest(a); !sparse {
		t.Fatal("expected sparse array")
	}

	const aboveMax = int64(heap.MaxArrayIndex) + 1 // 2^32 - 1
	const wrapZero = int64(1) << 32                // uint32(wrapZero) == 0
	const maxSafe = (int64(1) << 53) - 1

	// Above MaxArrayIndex with no large-index properties, SkipHoles must skip cleanly to end
	// without wrapping uint32(1<<32) to index 0.
	if got := heap.RealmSkipHoles(r, a, wrapZero, wrapZero+10); got != wrapZero+10 {
		t.Errorf("SkipHoles(i=1<<32) = %d, want %d", got, wrapZero+10)
	}
	if got := heap.RealmSkipHoles(r, a, aboveMax, aboveMax+10); got != aboveMax+10 {
		t.Errorf("SkipHoles(i=MaxArrayIndex+1) = %d, want %d", got, aboveMax+10)
	}
	if got := heap.RealmSkipHoles(r, a, 1, wrapZero+10); got != wrapZero+10 {
		t.Errorf("SkipHoles(1, 1<<32+10) = %d, want %d", got, wrapZero+10)
	}
	// Starting above 2^53 - 1 must return i unchanged, and end above 2^53 must clamp to 2^53.
	if got := heap.RealmSkipHoles(r, a, maxSafe+1, maxSafe+10); got != maxSafe+1 {
		t.Errorf("SkipHoles(i=2^53) = %d, want %d", got, maxSafe+1)
	}
	if got := heap.RealmSkipHoles(r, a, aboveMax, maxSafe+10); got != maxSafe+1 {
		t.Errorf("SkipHoles(aboveMax, 2^53+9) = %d, want %d", got, maxSafe+1)
	}

	// Adding a large-index property stops forward and backward hole skips at that index.
	const largeIdx = int64(1) << 40
	heap.SpaceAdd(r.Space, a, r.Intern(wtf8.String(strconv.FormatInt(largeIdx, 10))), heap.Number(42), heap.FlagsData)
	if got := heap.RealmSkipHoles(r, a, 1, maxSafe); got != largeIdx {
		t.Errorf("SkipHoles(1, maxSafe) with large key = %d, want %d", got, largeIdx)
	}
	if got := heap.RealmSkipHolesBackward(r, a, maxSafe, -1); got != largeIdx {
		t.Errorf("SkipHolesBackward(maxSafe, -1) with large key = %d, want %d", got, largeIdx)
	}
	if got := heap.RealmSkipHolesBackward(r, a, largeIdx-1, -1); got != 0 {
		t.Errorf("SkipHolesBackward(largeIdx-1, -1) = %d, want 0", got)
	}
}

func TestDefineMatchResultPropertiesRoomCheck(t *testing.T) {
	r := heap.NewTestArrayRealm()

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
		r.DefineMatchResultProperties(a, heap.Number(0), heap.Undefined, heap.Undefined)
	})
	assertPanics("DefineMatchResultPropertiesWithIndices with room=3", func() {
		a := r.NewArrayWithRoom(1, 3)
		r.DefineMatchResultPropertiesWithIndices(a, heap.Number(0), heap.Undefined, heap.Undefined, heap.Undefined)
	})

	a3 := r.NewArrayWithRoom(1, 3)
	r.DefineMatchResultProperties(a3, heap.Number(0), heap.Undefined, heap.Undefined)
	if got := heap.ObjectSlotCount(a3); got != 3 {
		t.Errorf("DefineMatchResultProperties SlotCount = %d, want 3", got)
	}

	a4 := r.NewArrayWithRoom(1, 4)
	r.DefineMatchResultPropertiesWithIndices(a4, heap.Number(0), heap.Undefined, heap.Undefined, heap.Undefined)
	if got := heap.ObjectSlotCount(a4); got != 4 {
		t.Errorf("DefineMatchResultPropertiesWithIndices SlotCount = %d, want 4", got)
	}
}

func TestWeakTableClearsEmptyPrims(t *testing.T) {
	first, table := heap.NewWeakTable(), heap.NewWeakTable()
	kept := heap.ObjectValue(heap.NewObject(nil))
	first.Set(kept, heap.Number(0))
	table.Set(kept, heap.Number(1))
	// Grow weakPrims slots above minShrinkWeakPrimSlots (64) with temporary keys, let them be
	// collected, and trigger a non-shrinking rebuild (same GC epoch / recent insert) so slots
	// stay > 64 with only kept alive; deleting kept then empties weakPrims and clears t.prims.
	func() {
		temp := make([]heap.Value, 120)
		for i := range temp {
			temp[i] = heap.ObjectValue(heap.NewObject(nil))
			first.Set(temp[i], heap.Number(0))
			table.Set(temp[i], heap.Number(float64(i+2)))
		}
	}()
	for range 5 {
		runtime.GC()
		// Insert and delete a key to trigger rebuild while len(slots) > 64.
		k := heap.ObjectValue(heap.NewObject(nil))
		first.Set(k, heap.Number(0))
		table.Set(k, heap.Number(99))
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
	table.Set(kept, heap.Number(42))
	if v, ok := table.Get(kept); !ok || v.Number() != 42 {
		t.Errorf("Get(kept) after re-insert = (%v, %v), want (42, true)", v.Number(), ok)
	}
	runtime.KeepAlive(first)
}

func TestCurrentGCEpochAdvancesUnderConcurrentLoad(t *testing.T) {
	start := heap.CurrentGCEpoch()
	var stop atomic.Bool
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for !stop.Load() {
				_ = heap.CurrentGCEpoch()
				runtime.Gosched()
			}
		})
	}
	advanced := false
	for range 20 {
		runtime.GC()
		if heap.CurrentGCEpoch() != start {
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
	r := heap.NewTestArrayRealm()
	pad := strings.Repeat("x", 100*1024)
	for i := range 200 {
		_ = r.Intern(wtf8.String(strconv.Itoa(i) + pad))
	}
	// Ensure at least two completed GC cycles have elapsed since the last sweep so
	// largeStringAddHash can sweep dead entries.
	runtime.GC()
	runtime.GC()
	// Insert more large strings; sweep must still run even after addedBytes >= 4 MiB.
	for i := 200; i < 300; i++ {
		_ = r.Intern(wtf8.String(strconv.Itoa(i) + pad))
	}
	if got := heap.LargeInternedCountForTest(r); got > 150 {
		t.Errorf("LargeInternedCountForTest = %d, want <= 150 after sweep", got)
	}
}

func TestSparseIndexCacheReleasedOnInvalidationAndSweepStale(t *testing.T) {
	t.Run("Invalidation", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		o := heap.NewObject(heap.RealmObjectShape(r))
		heap.ObjectMakePrivate(o)
		const n = 4200
		keys := make([]*heap.Object, n)
		for i := range n {
			k := r.Intern(wtf8.String(strconv.Itoa(i + 100000)))
			keys[i] = k
			heap.SpaceAdd(r.Space, o, k, heap.Number(float64(i)), heap.FlagsData)
		}
		if got := len(heap.PopulateSparseIndexCacheForTest(o)); got != n {
			t.Fatalf("PopulateSparseIndexCacheForTest len = %d, want %d", got, n)
		}
		if heap.SparseIndexCacheCapForTest(r.Space) <= 4096 {
			t.Fatalf("expected sparse index cache cap > 4096, got %d", heap.SparseIndexCacheCapForTest(r.Space))
		}
		for i := range 20 {
			heap.SpaceDeletePlainNamed(r.Space, o, keys[i])
		}
		if got := heap.SparseIndexCacheCapForTest(r.Space); got != n-20 {
			t.Errorf("SparseIndexCacheCapForTest after 20 removals = %d, want %d", got, n-20)
		}
		for i := 20; i < n; i++ {
			heap.SpaceDeletePlainNamed(r.Space, o, keys[i])
		}
		if got := heap.SparseIndexCacheCapForTest(r.Space); got != 0 {
			t.Errorf("SparseIndexCacheCapForTest after removing all keys = %d, want 0", got)
		}
	})

	t.Run("SweepStaleOnCollectedShape", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		func() {
			o := heap.NewObject(heap.RealmObjectShape(r))
			heap.ObjectMakePrivate(o)
			const n = 4200
			for i := range n {
				k := r.Intern(wtf8.String(strconv.Itoa(i + 200000)))
				heap.SpaceAdd(r.Space, o, k, heap.Number(float64(i)), heap.FlagsData)
			}
			_ = heap.PopulateSparseIndexCacheForTest(o)
		}()
		for range 5 {
			runtime.GC()
			heap.SpaceSweepStale(r.Space, nil)
			if heap.SparseIndexCacheCapForTest(r.Space) == 0 {
				break
			}
		}
		if got := heap.SparseIndexCacheCapForTest(r.Space); got != 0 {
			t.Errorf("SparseIndexCacheCapForTest after GC + SweepStale = %d, want 0", got)
		}
	})
}

func TestIndexCachesSweepDeadEntriesOnInsert(t *testing.T) {
	t.Run("SparseIndexCache", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		func() {
			o := heap.NewObject(heap.RealmObjectShape(r))
			heap.ObjectMakePrivate(o)
			const n = 500
			for i := range n {
				k := r.Intern(wtf8.String(strconv.Itoa(i + 300000)))
				heap.SpaceAdd(r.Space, o, k, heap.Number(float64(i)), heap.FlagsData)
			}
			if got := len(heap.PopulateSparseIndexCacheForTest(o)); got != n {
				t.Fatalf("PopulateSparseIndexCacheForTest len = %d, want %d", got, n)
			}
		}()

		live := heap.NewObject(heap.RealmObjectShape(r))
		heap.ObjectMakePrivate(live)
		k := r.Intern(wtf8.String("999999"))
		heap.SpaceAdd(r.Space, live, k, heap.Number(1), heap.FlagsData)

		// Advance GC cycles without calling SpaceSweepStale (simulating a single Evaluate),
		// then insert live into the cache and verify the dead entry was swept.
		for range 10 {
			runtime.GC()
			runtime.GC()
			if got := len(heap.PopulateSparseIndexCacheForTest(live)); got != 1 {
				t.Fatalf("PopulateSparseIndexCacheForTest(live) len = %d, want 1", got)
			}
			if heap.SparseIndexCacheCountForTest(r.Space) == 1 && heap.SparseIndexCacheCapForTest(r.Space) == 1 {
				break
			}
			// Create a fresh object so the next iteration executes insert() rather than hitting live.
			live = heap.NewObject(heap.RealmObjectShape(r))
			heap.ObjectMakePrivate(live)
			heap.SpaceAdd(r.Space, live, k, heap.Number(1), heap.FlagsData)
		}
		if got := heap.SparseIndexCacheCountForTest(r.Space); got != 1 {
			t.Errorf("SparseIndexCacheCountForTest after GC + insert = %d, want 1", got)
		}
		if got := heap.SparseIndexCacheCapForTest(r.Space); got != 1 {
			t.Errorf("SparseIndexCacheCapForTest after GC + insert = %d, want 1", got)
		}
		runtime.KeepAlive(live)
	})

	t.Run("LargeIndexCache", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		const base int64 = 1 << 33
		func() {
			o := heap.NewObject(heap.RealmObjectShape(r))
			heap.ObjectMakePrivate(o)
			const n = 500
			for i := range n {
				k := r.Intern(wtf8.String(strconv.FormatInt(base+int64(i), 10)))
				heap.SpaceAdd(r.Space, o, k, heap.Number(float64(i)), heap.FlagsData)
			}
			if got, ok := heap.LargeIndexCacheNextGEForTest(r.Space, o, base); !ok || got != base {
				t.Fatalf("LargeIndexCacheNextGEForTest = (%d, %t), want (%d, true)", got, ok, base)
			}
		}()

		const liveIdx int64 = 1 << 34
		live := heap.NewObject(heap.RealmObjectShape(r))
		heap.ObjectMakePrivate(live)
		k := r.Intern(wtf8.String(strconv.FormatInt(liveIdx, 10)))
		heap.SpaceAdd(r.Space, live, k, heap.Number(1), heap.FlagsData)

		for range 10 {
			runtime.GC()
			runtime.GC()
			if got, ok := heap.LargeIndexCacheNextGEForTest(r.Space, live, liveIdx); !ok || got != liveIdx {
				t.Fatalf("LargeIndexCacheNextGEForTest(live) = (%d, %t), want (%d, true)", got, ok, liveIdx)
			}
			if heap.LargeIndexCacheCountForTest(r.Space) == 1 && heap.LargeIndexCacheCapForTest(r.Space) == 1 {
				break
			}
			live = heap.NewObject(heap.RealmObjectShape(r))
			heap.ObjectMakePrivate(live)
			heap.SpaceAdd(r.Space, live, k, heap.Number(1), heap.FlagsData)
		}
		if got := heap.LargeIndexCacheCountForTest(r.Space); got != 1 {
			t.Errorf("LargeIndexCacheCountForTest after GC + insert = %d, want 1", got)
		}
		if got := heap.LargeIndexCacheCapForTest(r.Space); got != 1 {
			t.Errorf("LargeIndexCacheCapForTest after GC + insert = %d, want 1", got)
		}
		runtime.KeepAlive(live)
	})
}

func TestCrossRealmSubstringDetachesLargeBacking(t *testing.T) {
	realmA, realmB := heap.NewTestTwoRealms()
	big := realmA.NewString(wtf8.String(strings.Repeat("a", 32768)))
	// Substring <= 4096 bytes detaches immediately.
	if detached := realmA.Substring(big, 0, 4096); heap.SharesStringBacking(big, detached) {
		t.Error("4096-byte substring still shares 32768-byte backing buffer")
	}
	// Substring of 16384 bytes (> 4096 and > 32768/4) stays shared with backingLen=32768 in stringMeta.
	mid := realmA.Substring(big, 0, 16384)
	if !heap.SharesStringBacking(big, mid) {
		t.Fatal("expected mid to share backing with big")
	}
	// Taking a 5000-byte substring (> 4096, > 16384/4, <= 32768/4) in realmB must detach because
	// mid records backingLen=32768.
	sub := realmB.Substring(mid, 0, 5000)
	if heap.SharesStringBacking(big, sub) {
		t.Error("5000-byte substring in another realm still shares 32768-byte backing buffer")
	}
}

func TestLegacyRegExpStaticsCopyForeignString(t *testing.T) {
	realmA, realmB := heap.NewTestTwoRealms()
	foreign := realmA.NewString(wtf8.String(strings.Repeat("z", 100)))
	heap.RealmSetLegacyRegExpInput(realmB, foreign)
	if got := heap.ShapeRealm(heap.ValueRawObject(heap.RealmLegacyRegExpInput(realmB))); got != nil {
		t.Errorf("LegacyRegExpInput realm = %p, want nil", got)
	}
	heap.RealmUpdateLegacyRegExpStaticProperties2(realmB, foreign, 0, 10)
	str, _ := heap.RealmLegacyRegExpMatch(realmB)
	if got := heap.ShapeRealm(heap.ValueRawObject(str)); got != nil {
		t.Errorf("LegacyRegExpMatch subject realm = %p, want nil", got)
	}
}

func TestBuilderBackingLenDetach(t *testing.T) {
	r, _ := heap.NewTestTwoRealms()
	var sb strings.Builder
	sb.Grow(32768)
	sb.WriteString(strings.Repeat("a", 10000))
	built := r.NewStdBuilderString(&sb, true)
	// 5000 bytes > 4096 and > 10000/4, so it only detaches if the 32768-byte builder backing was preserved.
	sub := r.Substring(built, 0, 5000)
	if heap.SharesStringBacking(built, sub) {
		t.Error("5000-byte substring of 10000-byte string built in 32768-byte builder still shares backing array")
	}
}

func TestElemsDataGCLivenessAndRelease(t *testing.T) {
	r := heap.NewTestArrayRealm()
	arr := r.NewArray(nil)
	var w0, w1 weak.Pointer[heap.Object]
	func() {
		o0 := heap.NewObject(heap.RealmObjectShape(r))
		o1 := heap.NewObject(heap.RealmObjectShape(r))
		w0 = weak.Make(o0)
		w1 = weak.Make(o1)
		heap.ObjectPushElement(arr, heap.ObjectValue(o0))
		heap.ObjectPushElement(arr, heap.ObjectValue(o1))
	}()
	for range 3 {
		runtime.GC()
	}
	if w0.Value() == nil || w1.Value() == nil {
		t.Fatalf("boxed array elements were prematurely collected: w0=%v w1=%v", w0.Value(), w1.Value())
	}
	heap.PollerTruncateElements(&r.Space.Poller, arr, 1)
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

func TestNewObjectFromPropertiesShrinksOversizedSlots(t *testing.T) {
	r := heap.NewTestArrayRealm()
	const n = 2000

	t.Run("DuplicateKeys", func(t *testing.T) {
		k := heap.NamedKey(r.Intern("dup"))
		keys := make([]heap.PropKey, n)
		vals := make([]heap.Value, n)
		for i := range n {
			keys[i] = k
			vals[i] = heap.Number(float64(i))
		}
		o := r.NewObjectFromProperties(keys, vals)
		if got := heap.ObjectSlotCount(o); got != 1 {
			t.Fatalf("ObjectSlotCount = %d, want 1", got)
		}
		if got := heap.ObjectSlotRoomForTest(o); got >= heap.MinPrivateShrinkCap {
			t.Errorf("ObjectSlotRoom = %d for 1 live slot, want < %d", got, heap.MinPrivateShrinkCap)
		}
	})

	t.Run("IndexKeysOnly", func(t *testing.T) {
		keys := make([]heap.PropKey, n)
		vals := make([]heap.Value, n)
		for i := range n {
			keys[i] = heap.IndexKey(uint32(i))
			vals[i] = heap.Number(float64(i))
		}
		o := r.NewObjectFromProperties(keys, vals)
		if got := heap.ObjectSlotCount(o); got != 0 {
			t.Fatalf("ObjectSlotCount = %d, want 0", got)
		}
		if got := heap.ObjectSlotRoomForTest(o); got != 0 {
			t.Errorf("ObjectSlotRoom = %d for 0 live slots, want 0", got)
		}
	})
}

func TestClonedObjectReleasesLargeElemsAfterDelete(t *testing.T) {
	const ne = 2048
	makeSrc := func(r *heap.RealmPart) *heap.Object {
		o := heap.NewObject(heap.RealmObjectShape(r))
		for i := range ne {
			heap.RealmAddIndex(r, o, uint32(i), heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r))), heap.FlagsData)
		}
		heap.SpaceAdd(r.Space, o, r.Intern("a"), heap.Number(1), heap.FlagsData)
		heap.SpaceAdd(r.Space, o, r.Intern("b"), heap.Number(2), heap.FlagsData)
		return o
	}

	for _, tc := range []struct {
		name  string
		clone func(r *heap.RealmPart, src *heap.Object) *heap.Object
	}{
		{
			name: "RealmCloneOrdinaryObject",
			clone: func(r *heap.RealmPart, src *heap.Object) *heap.Object {
				cloned, ok := heap.RealmCloneOrdinaryObject(r, src)
				if !ok {
					t.Fatal("RealmCloneOrdinaryObject returned false")
				}
				return cloned
			},
		},
		{
			name: "ObjectTakeDataProperties",
			clone: func(r *heap.RealmPart, src *heap.Object) *heap.Object {
				dst := heap.NewObject(heap.RealmObjectShape(r))
				if !heap.ObjectTakeDataProperties(dst, src) {
					t.Fatal("ObjectTakeDataProperties returned false")
				}
				return dst
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := heap.NewTestArrayRealm()
			cloned := tc.clone(r, makeSrc(r))
			ref := heap.WeakElemsBackingForTest(cloned)
			if ref.Value() == nil {
				t.Fatal("WeakElemsBackingForTest returned nil before delete")
			}
			for i := range ne {
				if heap.ObjectHasElementAt(cloned, uint32(i)) {
					heap.RealmDeleteElement(r, cloned, uint32(i))
				}
			}
			if got := heap.ObjectElemRoom(cloned); got != 0 {
				t.Errorf("ObjectElemRoom after deleting all elements = %d, want 0", got)
			}
			collected := false
			for range 15 {
				runtime.GC()
				if ref.Value() == nil {
					collected = true
					break
				}
			}
			if !collected {
				t.Error("cloned object retained large elems backing array after deleting all elements")
			}
			if got := heap.ObjectSlotCount(cloned); got < 2 {
				t.Errorf("ObjectSlotCount = %d, want >= 2", got)
			}
			runtime.KeepAlive(cloned)
		})
	}
}

func TestRealmReplaceOwnReleasesElems(t *testing.T) {
	const ne = 2048
	r := heap.NewTestArrayRealm()
	arr := heap.NewArray(heap.RealmArrayShape(r), nil)
	for i := range ne {
		heap.RealmAddIndex(r, arr, uint32(i), heap.Number(float64(i)), heap.FlagsData)
	}
	// Ensure boxed storage so WeakElemsBackingForTest tracks the dense Value slice.
	heap.RealmAddIndex(r, arr, ne, heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r))), heap.FlagsData)
	ref := heap.WeakElemsBackingForTest(arr)
	if ref.Value() == nil {
		t.Fatal("WeakElemsBackingForTest returned nil before replace")
	}
	for i := range ne + 1 {
		heap.RealmReplaceOwn(r, arr, heap.IndexKey(uint32(i)), heap.Number(float64(i)), heap.FlagEnumerable)
	}
	if got := heap.ObjectElemRoom(arr); got != 0 {
		t.Errorf("ObjectElemRoom after replacing all elements with non-FlagsData = %d, want 0", got)
	}
	collected := false
	for range 15 {
		runtime.GC()
		if ref.Value() == nil {
			collected = true
			break
		}
	}
	if !collected {
		t.Error("RealmReplaceOwn retained dense elems backing array after moving all elements to shape")
	}
	if got := heap.ObjectSlotCount(arr); got != ne+1 {
		t.Errorf("ObjectSlotCount = %d, want %d", got, ne+1)
	}
	runtime.KeepAlive(arr)
}

func TestSparsifyElemsNonPlainClass(t *testing.T) {
	const ne = 2048
	r := heap.NewTestArrayRealm()
	o := heap.NewObjectWithState(heap.RealmObjectShape(r), heap.ClassDate, 0.0)
	for i := range ne {
		heap.RealmAddIndex(r, o, uint32(i), heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r))), heap.FlagsData)
	}
	ref := heap.WeakElemsBackingForTest(o)
	if ref.Value() == nil {
		t.Fatal("WeakElemsBackingForTest returned nil before delete")
	}
	for i := range ne {
		if heap.ObjectHasElementAt(o, uint32(i)) {
			heap.RealmDeleteElement(r, o, uint32(i))
		}
	}
	if got := heap.ObjectElemRoom(o); got != 0 {
		t.Errorf("ObjectElemRoom on ClassDate after deleting all elements = %d, want 0", got)
	}
	collected := false
	for range 15 {
		runtime.GC()
		if ref.Value() == nil {
			collected = true
			break
		}
	}
	if !collected {
		t.Error("ClassDate object retained dense elems backing array after deleting all elements")
	}
	runtime.KeepAlive(o)
}

func TestNewObjectFromPropertiesUnpolledShrinksAndDensifies(t *testing.T) {
	r := heap.NewTestArrayRealm()

	t.Run("DuplicateKeysShrinksSlots", func(t *testing.T) {
		const n = 2000
		k := heap.NamedKey(r.Intern("dup"))
		keys := make([]heap.PropKey, n)
		vals := make([]heap.Value, n)
		for i := range n {
			keys[i] = k
			vals[i] = heap.Number(float64(i))
		}
		o := r.NewObjectFromPropertiesUnpolled(keys, vals)
		if got := heap.ObjectSlotCount(o); got != 1 {
			t.Fatalf("ObjectSlotCount = %d, want 1", got)
		}
		if got := heap.ObjectSlotRoomForTest(o); got >= heap.MinPrivateShrinkCap {
			t.Errorf("ObjectSlotRoom = %d for 1 live slot, want < %d", got, heap.MinPrivateShrinkCap)
		}
	})

	t.Run("ReverseIndexKeysDensifies", func(t *testing.T) {
		const n = 100
		keys := make([]heap.PropKey, n)
		vals := make([]heap.Value, n)
		for i := range n {
			idx := uint32(n - 1 - i)
			keys[i] = heap.IndexKey(idx)
			vals[i] = heap.Number(float64(idx))
		}
		o := r.NewObjectFromPropertiesUnpolled(keys, vals)
		if got := heap.ObjectElemCount(o); got != n {
			t.Errorf("ObjectElemCount = %d, want %d", got, n)
		}
		if got := heap.ObjectSlotCount(o); got != 0 {
			t.Errorf("ObjectSlotCount = %d, want 0", got)
		}
		if got := heap.ObjectSlotRoomForTest(o); got != 0 {
			t.Errorf("ObjectSlotRoom = %d, want 0", got)
		}
		for i := range n {
			v, ok := heap.ObjectElementAt(o, uint32(i))
			if !ok {
				t.Fatalf("missing dense element at %d", i)
			}
			if got := v.Number(); got != float64(i) {
				t.Errorf("element[%d] = %v, want %d", i, got, i)
				break
			}
		}
	})
}

func TestSparseIndexCacheNoShadingOnUnrelatedOps(t *testing.T) {
	r := heap.NewTestArrayRealm()
	keyA := r.Intern("a")
	keyB := r.Intern("b")
	keyIdx := r.Intern("100000")

	var deadShape weak.Pointer[heap.Shape]
	func() {
		sparse := heap.NewObject(heap.RealmObjectShape(r))
		heap.ObjectMakePrivate(sparse)
		heap.SpaceAdd(r.Space, sparse, keyIdx, heap.Number(1), heap.FlagsData)
		if got := heap.PopulateSparseIndexCacheForTest(sparse); len(got) != 1 || got[0] != 100000 {
			t.Fatalf("PopulateSparseIndexCacheForTest = %v, want [100000]", got)
		}
		deadShape = weak.Make(heap.ObjectShape(sparse))
	}()

	// Hammer unrelated SpaceAdd/SpaceRemove operations while concurrent GC cycles run.
	var cycles atomic.Int32
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Go(func() {
		for !stop.Load() {
			runtime.GC()
			cycles.Add(1)
			runtime.Gosched()
		}
	})

	for i := 0; cycles.Load() < 4; i++ {
		o := heap.NewObject(heap.RealmObjectShape(r))
		heap.SpaceAdd(r.Space, o, keyA, heap.Number(1), heap.FlagsData)
		heap.SpaceAdd(r.Space, o, keyB, heap.Number(2), heap.FlagsData)
		heap.SpaceRemove(r.Space, o, keyB)
		if i&63 == 0 {
			runtime.Gosched()
		}
	}
	stop.Store(true)
	wg.Wait()
	if deadShape.Value() != nil {
		t.Error("dead sparse Shape was shaded/retained by unrelated SpaceAdd/SpaceRemove")
	}

	// Verify sparseIndices still tracks add/remove on the cached sparse shape itself.
	sparse := heap.NewObject(heap.RealmObjectShape(r))
	heap.ObjectMakePrivate(sparse)
	heap.SpaceAdd(r.Space, sparse, keyIdx, heap.Number(1), heap.FlagsData)
	if got := heap.PopulateSparseIndexCacheForTest(sparse); len(got) != 1 || got[0] != 100000 {
		t.Fatalf("PopulateSparseIndexCacheForTest = %v, want [100000]", got)
	}
	keyIdx2 := r.Intern("200000")
	heap.SpaceAdd(r.Space, sparse, keyIdx2, heap.Number(2), heap.FlagsData)
	if got := heap.PopulateSparseIndexCacheForTest(sparse); len(got) != 2 || got[0] != 100000 || got[1] != 200000 {
		t.Errorf("after SpaceAdd: indices = %v, want [100000 200000]", got)
	}
	heap.SpaceRemove(r.Space, sparse, keyIdx)
	if got := heap.PopulateSparseIndexCacheForTest(sparse); len(got) != 1 || got[0] != 200000 {
		t.Errorf("after SpaceRemove: indices = %v, want [200000]", got)
	}
}

func TestSparseIndexCacheMRUAndClearObjSparse(t *testing.T) {
	r := heap.NewTestArrayRealm()
	k1 := r.Intern("100000")
	k3 := r.Intern("300000")

	a := r.NewArray(nil)
	heap.RealmAddIndex(r, a, 100000, heap.Number(1), heap.FlagsData)
	heap.RealmAddIndex(r, a, 200000, heap.Number(2), heap.FlagsData)

	b := r.NewArray(nil)
	heap.RealmAddIndex(r, b, 300000, heap.Number(3), heap.FlagsData)

	// Alternating queries across two sparse objects must keep both in the MRU cache.
	if got := heap.PopulateSparseIndexCacheForTest(a); len(got) != 2 || got[0] != 100000 || got[1] != 200000 {
		t.Fatalf("a indices = %v, want [100000 200000]", got)
	}
	if got := heap.PopulateSparseIndexCacheForTest(b); len(got) != 1 || got[0] != 300000 {
		t.Fatalf("b indices = %v, want [300000]", got)
	}
	if got := heap.SparseIndicesCapForTest(r); got != 3 {
		t.Errorf("SparseIndicesCapForTest with 2 cached sparse shapes = %d, want 3", got)
	}

	// Deleting the last sparse index key from a cached shape clears objSparse.
	heap.SpaceRemove(r.Space, b, k3)
	if _, sparse := heap.ElemsLenAndSparseForTest(b); sparse {
		t.Error("objSparse remained set after deleting the last cached sparse index")
	}

	// Deleting the last sparse index key from an uncached shape clears objSparse on next scan.
	c := r.NewArray(nil)
	heap.RealmAddIndex(r, c, 100000, heap.Number(1), heap.FlagsData)
	heap.SpaceRemove(r.Space, c, k1)
	if got := heap.PopulateSparseIndexCacheForTest(c); len(got) != 0 {
		t.Errorf("c indices after delete = %v, want empty", got)
	}
	if _, sparse := heap.ElemsLenAndSparseForTest(c); sparse {
		t.Error("objSparse remained set after scan confirmed zero sparse indices")
	}
}

func TestSpaceDeletePlainNamedFirstTimeMigratesSparseIndices(t *testing.T) {
	r := heap.NewTestArrayRealm()
	extraKey := r.Intern("extra")

	a := r.NewArray(nil)
	heap.RealmAddIndex(r, a, 100000, heap.Number(1), heap.FlagsData)
	heap.SpaceAdd(r.Space, a, extraKey, heap.Number(2), heap.FlagsData)

	if got := heap.PopulateSparseIndexCacheForTest(a); len(got) != 1 || got[0] != 100000 {
		t.Fatalf("PopulateSparseIndexCacheForTest = %v, want [100000]", got)
	}
	oldShape := heap.ObjectShape(a)

	// First-time deletion of a non-index property from a shared shape takes the old.without(key)
	// path in SpaceDeletePlainNamed and must migrate the sparseIndices entry to the new shape.
	deleted, handled := heap.SpaceDeletePlainNamed(r.Space, a, extraKey)
	if !deleted || !handled {
		t.Fatalf("SpaceDeletePlainNamed = (%v, %v), want (true, true)", deleted, handled)
	}
	newShape := heap.ObjectShape(a)
	if newShape == oldShape {
		t.Fatal("expected shape to change after SpaceDeletePlainNamed")
	}
	if !heap.SparseIndexCacheHasShapeForTest(r.Space, newShape) {
		t.Error("sparseIndices did not migrate cached entry on first-time SpaceDeletePlainNamed")
	}
	if heap.SparseIndexCacheHasShapeForTest(r.Space, oldShape) {
		t.Error("sparseIndices retained stale old shape after first-time SpaceDeletePlainNamed")
	}
}

func TestSparseIndexCacheFlatBasedRootShape(t *testing.T) {
	tests := []struct {
		name  string
		extra int
	}{
		{
			name:  "SmallFlatRoot",
			extra: 2,
		},
		{
			name:  "TableFlatRoot",
			extra: 16,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := heap.NewTestArrayRealm()
			a := r.NewArray(nil)
			heap.ObjectMakePrivate(a)
			heap.RealmAddIndex(r, a, 100000, heap.Number(1), heap.FlagsData)
			for i := range tc.extra {
				heap.SpaceAdd(r.Space, a, r.Intern(wtf8.FromASCII("k"+strconv.Itoa(i))), heap.Number(float64(i)), heap.FlagsData)
			}
			heap.ObjectShareShapeForTest(a)
			// Add a non-index property so ensure walks a shared parent chain down to the flatBased root.
			heap.SpaceAdd(r.Space, a, r.Intern("child"), heap.Number(9), heap.FlagsData)

			got := heap.PopulateSparseIndexCacheForTest(a)
			if len(got) != 1 || got[0] != 100000 {
				t.Errorf("PopulateSparseIndexCacheForTest = %v, want [100000]", got)
			}
			if !heap.ObjectIsSparse(a) {
				t.Error("objSparse was falsely cleared on flatBased root shape")
			}
		})
	}
}

func TestRealmShiftSparseElementsChargesTableAlloc(t *testing.T) {
	r := heap.NewTestArrayRealm()
	n := poll.AllocLimit[struct {
		k *heap.Object
		v heap.Prop
	}]() + 1

	a := r.NewArray(nil)
	heap.ObjectMakePrivate(a)
	const base = uint32(100000)
	for i := range n {
		heap.RealmAddIndex(r, a, base+uint32(i), heap.Number(float64(i)), heap.FlagsData)
	}
	// Pre-intern shifted keys so RealmIndexName does not trigger unrelated allocations.
	for i := range n {
		_ = heap.RealmIndexName(r, base+uint32(i)-1)
	}

	heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
	defer heap.PollerStopPollWatchdog(&r.Space.Poller)

	_, ok := heap.RealmShiftSparseElements(r, a)
	if !ok {
		t.Fatal("RealmShiftSparseElements returned ok=false")
	}
	polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller)
	// n = AllocLimit + 1 is below poll.Interval, so the two index-paced loops stay below one
	// poll on their own; poll.MakeMap for s.table must cross the allocation budget and poll.
	if polls < 1 {
		t.Errorf("RealmShiftSparseElements polls = %d for n=%d (> AllocLimit), want >= 1", polls, n)
	}
}

func TestSparseIndexCachePrototypeNoThrash(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping large sparse index cache test in short mode")
	}
	r := heap.NewTestArrayRealm()
	sp := r.Space

	// Build a prototype with 1 sparse index and a receiver with > maxIndexCacheTotal (1<<18)
	// sparse indices. Alternating lookups along the prototype chain must not evict the large
	// receiver entry.
	proto := heap.NewObject(heap.RealmObjectShape(r))
	heap.SpaceAdd(sp, proto, heap.RealmIndexName(r, 999999), heap.Number(1), heap.FlagsData)

	recv := heap.NewObject(heap.RealmShapeFor(r, proto))
	heap.ObjectMakePrivate(recv)
	const n = (1 << 18) + 16
	for i := range uint32(n) {
		heap.SpaceAdd(sp, recv, heap.RealmIndexName(r, 1000000+i*2), heap.Number(float64(i)), heap.FlagsData)
	}

	// Populate both cache entries once.
	if _, ok := heap.SpaceSparsePrevLE(sp, recv, 1000000+uint32(n)*2); !ok {
		t.Fatal("expected sparse index on receiver")
	}
	if _, ok := heap.SpaceSparsePrevLE(sp, proto, 999999); !ok {
		t.Fatal("expected sparse index on prototype")
	}
	if !heap.SparseIndexCacheHasShapeForTest(sp, heap.ObjectShape(recv)) {
		t.Error("large receiver shape was evicted by 1-element prototype")
	}
	if !heap.SparseIndexCacheHasShapeForTest(sp, heap.ObjectShape(proto)) {
		t.Error("prototype shape was not cached alongside large receiver")
	}

	// Alternating queries must hit the cache with zero polls (no rebuilds).
	heap.PollerResetAllocDebt(&sp.Poller)
	heap.PollerStartPollWatchdog(&sp.Poller, 0, nil)
	for i := range 100 {
		if _, ok := heap.SpaceSparsePrevLE(sp, recv, 1000000+uint32(i)*2); !ok {
			t.Fatalf("receiver lookup %d missed", i)
		}
		if _, ok := heap.SpaceSparsePrevLE(sp, proto, 999999); !ok {
			t.Fatalf("prototype lookup %d missed", i)
		}
	}
	polls, _ := heap.PollerStopPollWatchdog(&sp.Poller)
	if polls != 0 {
		t.Errorf("polls = %d for 100 alternating receiver/prototype lookups, want 0", polls)
	}
}

func TestHoleyTruncateAndSparsifyPowerOfTwo(t *testing.T) {
	makeHoleyBoxed := func(r *heap.RealmPart, total, liveFrom, liveTo int) *heap.Object {
		elems := make([]heap.Value, total)
		for i := range elems {
			elems[i] = heap.Hole
		}
		for i := liveFrom; i < liveTo; i++ {
			elems[i] = r.NewString("x")
		}
		return r.NewArray(elems)
	}

	t.Run("truncate_releases_all_hole_prefix", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		a := makeHoleyBoxed(r, 8192, 4096, 8192)
		heap.PollerTruncateElements(&r.Space.Poller, a, 4096)
		if heap.ObjectLength(a) != 4096 {
			t.Errorf("truncated length = %d, want 4096", heap.ObjectLength(a))
		}
		if room := heap.ObjectElemRoom(a); room != 0 {
			t.Errorf("truncated all-hole array ObjectElemRoom = %d, want 0", room)
		}
	})

	t.Run("delete_power_of_two_sparsifies", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		// Exact power of two: n = 2048, threshold = 2048 / 16 = 128.
		// Start with 127 live elements (< threshold) and delete until sparsified.
		a := makeHoleyBoxed(r, 2048, 0, 127)
		for i := range uint32(127) {
			if heap.ObjectElemRoom(a) == 0 {
				break
			}
			if !heap.RealmDeleteElement(r, a, i) {
				t.Fatalf("RealmDeleteElement(%d) returned false", i)
			}
		}
		if room := heap.ObjectElemRoom(a); room != 0 {
			t.Errorf("power-of-two array ObjectElemRoom after deleting live elements = %d, want 0", room)
		}
	})
}

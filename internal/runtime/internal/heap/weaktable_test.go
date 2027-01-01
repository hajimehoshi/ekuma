// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func newKeys(n int) []heap.Value {
	keys := make([]heap.Value, n)
	for i := range keys {
		keys[i] = heap.ObjectValue(heap.NewObject(nil))
	}
	return keys
}

// useLightly deletes and sets the entries of keys in t a few times in each of several cycles of
// garbage collection, and stops early once done reports true. It returns the values it set last.
func useLightly(t *heap.WeakTable, keys []heap.Value, value func(i int) heap.Value, done func() bool) []heap.Value {
	last := make([]heap.Value, len(keys))
	for i, k := range keys {
		last[i], _ = t.Get(k)
	}
	for range 10 {
		runtime.GC()
		if done() {
			break
		}
		for i := range 128 {
			j := i % len(keys)
			t.Delete(keys[j])
			last[j] = value(i)
			t.Set(keys[j], last[j])
		}
	}
	return last
}

// TestWeakTableReleasesPrimitiveEntries tests that a table gives up the storage of its secondary
// primitive entries once most of them were deleted or their keys collected, and the table has
// been used only lightly for a while.
func TestWeakTableReleasesPrimitiveEntries(t *testing.T) {
	for _, collect := range []bool{false, true} {
		name := "deleted"
		if collect {
			name = "collected"
		}
		t.Run(name, func(t *testing.T) {
			const n, kept = 4000, 8
			// first holds the first entry of each key, so that the entries of table are secondary.
			first, table := heap.NewWeakTable(), heap.NewWeakTable()
			keys := newKeys(n)
			for i, k := range keys {
				first.Set(k, heap.Number(0))
				table.Set(k, heap.Number(float64(i)))
			}
			slots, block := heap.WeakPrimStorage(table)
			if collect {
				clear(keys[2*kept:])
			} else {
				for _, k := range keys[2*kept:] {
					table.Delete(k)
				}
			}
			steady, toggled := keys[:kept], keys[kept:2*kept]

			last := useLightly(table, toggled, func(i int) heap.Value {
				return heap.Number(float64(i))
			}, func() bool {
				return slots.Value() == nil && block.Value() == nil
			})
			if slots.Value() != nil {
				t.Error("the old slots are still reachable")
			}
			if block.Value() != nil {
				t.Error("the last old block is still reachable")
			}
			for i, k := range steady {
				if v, ok := table.Get(k); !ok || v.Number() != float64(i) {
					t.Errorf("steady entry %d: got %v, %t, want %d, true", i, v.Number(), ok, i)
				}
			}
			for i, k := range toggled {
				if v, ok := table.Get(k); !ok || !heap.SameValue(nil, v, last[i]) {
					t.Errorf("toggled entry %d: got %v, %t, want %v, true", i, v.Number(), ok, last[i].Number())
				}
			}
			runtime.KeepAlive(first)
		})
	}
}

// TestWeakTableShrinkKeepsValueCleanup tests that a table that gave up the storage for its
// deleted heap values still releases the remaining values once it is collected.
func TestWeakTableShrinkKeepsValueCleanup(t *testing.T) {
	const n, kept = 4000, 8
	table := heap.NewWeakTable()
	keys := newKeys(n)
	for _, k := range keys {
		table.Set(k, heap.ObjectValue(heap.NewObject(nil)))
	}
	for _, k := range keys[2*kept:] {
		table.Delete(k)
	}
	keys = keys[:2*kept]
	useLightly(table, keys[kept:], func(int) heap.Value {
		return heap.ObjectValue(heap.NewObject(nil))
	}, func() bool {
		return false
	})

	values := make([]weak.Pointer[heap.Object], len(keys))
	for i, k := range keys {
		v, _ := table.Get(k)
		values[i] = weak.Make(heap.ValueRawObject(v))
	}
	table = nil
	released := func() bool {
		for _, v := range values {
			if v.Value() != nil {
				return false
			}
		}
		return true
	}
	// The values are released by a cleanup after the table is collected.
	for i := 0; i < 20 && !released(); i++ {
		runtime.GC()
	}
	if !released() {
		t.Error("the values of a collected table are still reachable")
	}
	runtime.KeepAlive(keys)
}

// TestStringTableSkipsSameEpochByteSweep verifies that interning many megabytes of large strings
// without a GC cycle does not repeatedly sweep the table on every byte budget threshold.
func TestStringTableSkipsSameEpochByteSweep(t *testing.T) {
	r := heap.NewTestArrayRealm()

	oldGC := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(oldGC)
	runtime.GC()
	// Align the string table epoch with the current GC epoch after disabling GC.
	heap.SyncStringTableEpochForTest(r)

	probe := wtf8.String("probe_short_interned_key")
	probeObj := r.Intern(probe)
	if !heap.InternedIsStrongForTest(r, probe) {
		t.Fatal("freshly interned short string should start strong")
	}

	// Intern > 2x internedBytesMinSweep (4 MiB) of large strings in the same GC epoch.
	pad := strings.Repeat("x", 512*1024)
	kept := make([]*heap.Object, 20)
	for i := range kept {
		s := wtf8.String(fmt.Sprintf("%04d%s", i, pad))
		kept[i] = r.Intern(s)
	}
	if !heap.InternedIsStrongForTest(r, probe) {
		t.Error("string table swept redundantly in the same GC epoch")
	}
	runtime.KeepAlive(probeObj)
	runtime.KeepAlive(kept)
}

// TestSweptTableEpochPeriodicSweep verifies that a large sweptTable sweeps after 256 inserts
// once two GC cycles have completed, without sweeping redundantly within the same or next GC epoch.
func TestSweptTableEpochPeriodicSweep(t *testing.T) {
	const base = 4096
	var tbl heap.SweptTableForTest
	vals := make([]int, base+1280)
	for i := range base {
		vals[i] = i
		tbl.Put(i, &vals[i], 1024, false)
	}
	oldGC := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(oldGC)
	gcAndAdvanceEpoch := func() {
		start := heap.CurrentGCEpoch()
		for range 10 {
			runtime.GC()
			runtime.Gosched()
			if heap.CurrentGCEpoch() != start {
				return
			}
		}
	}
	gcAndAdvanceEpoch()
	// Sweep once so inserts is 0 and sweepAt is 1.5*base (6144).
	tbl.Sweep()
	// Insert a strong probe entry and 512 more entries in the same GC epoch (no GC).

	probeKey := base
	vals[probeKey] = probeKey
	tbl.Put(probeKey, &vals[probeKey], 1024, false)
	if !tbl.IsStrong(probeKey) {
		t.Fatal("probe entry should start strong")
	}
	for i := 1; i <= 512; i++ {
		k := base + i
		vals[k] = k
		tbl.Put(k, &vals[k], 1024, false)
	}
	if !tbl.IsStrong(probeKey) {
		t.Error("sweptTable swept redundantly within the same GC epoch")
	}
	// A single completed GC cycle must not trigger the periodic weak sweep.
	gcAndAdvanceEpoch()
	for i := 513; i <= 768; i++ {
		k := base + i
		vals[k] = k
		tbl.Put(k, &vals[k], 1024, false)
	}
	if !tbl.IsStrong(probeKey) {
		t.Error("sweptTable swept after only one completed GC cycle")
	}
	// After a second GC cycle completes, 256 inserts must trigger the epoch sweep regardless of len(entries).
	gcAndAdvanceEpoch()
	for i := 769; i <= 1024; i++ {
		k := base + i
		vals[k] = k
		tbl.Put(k, &vals[k], 1024, false)
	}
	if tbl.IsStrong(probeKey) {
		t.Error("sweptTable did not sweep after 256 inserts across two GC epochs")
	}
	runtime.KeepAlive(vals)
}

// TestLargeInternedKeyReleasesBackingBytesWhenIdle verifies that a large interned string
// releases its cloned backing bytes once unreachable without further insertions, while kept
// large strings remain reachable and lookup without insertion does not populate the table.
func TestLargeInternedKeyReleasesBackingBytesWhenIdle(t *testing.T) {
	r := heap.NewTestArrayRealm()

	// Kept large string stays alive across GC.
	heap.SpaceStartBuiltins(r.Space)
	keptText := wtf8.String("kept_" + strings.Repeat("K", 4096))
	keptObj := r.Intern(keptText)
	heap.SpaceFinishBuiltins(r.Space)
	keptWeak := weak.Make(keptObj)
	keptObj = nil

	var wObj weak.Pointer[heap.Object]
	var wBacking weak.Pointer[byte]
	func() {
		dyn := wtf8.String("idle_" + strings.Repeat("Z", 4096))
		o := r.Intern(dyn)
		wObj = weak.Make(o)
		wBacking = heap.WeakStringBackingForTest(o)
	}()

	for range 20 {
		runtime.GC()
		if wObj.Value() == nil && wBacking.Value() == nil {
			break
		}
	}
	if wObj.Value() != nil {
		t.Error("large interned string object was not collected while idle")
	}
	if wBacking.Value() != nil {
		t.Error("large interned string backing bytes were not released while idle")
	}
	if keptWeak.Value() == nil {
		t.Error("kept large interned string was collected")
	}
	if got := heap.LookupInternedForTest(r, keptText); got != keptWeak.Value() {
		t.Error("lookup did not return the kept large string")
	}

	probe := wtf8.String("idle_" + strings.Repeat("Z", 4096))
	if got := heap.LookupInternedForTest(r, probe); got != nil {
		t.Error("lookup of collected large string returned non-nil")
	}
	// Lookup without insertion must not add an entry.
	missing := wtf8.String("missing_" + strings.Repeat("M", 4096))
	if got := heap.LookupInternedForTest(r, missing); got != nil {
		t.Error("lookup of absent large string returned non-nil")
	}
	reinterned := r.Intern(probe)
	if got := r.Intern(wtf8.String("idle_" + strings.Repeat("Z", 4096))); got != reinterned {
		t.Error("re-interned large string did not preserve canonical identity")
	}
	runtime.KeepAlive(reinterned)
	runtime.KeepAlive(r)
}

// TestLargeStringTableCollisionsAndReplacement verifies full WTF-8 content checks on hash
// collisions, replacement of dead entries in place, and bucket cleanup on sweep.
func TestLargeStringTableCollisionsAndReplacement(t *testing.T) {
	r := heap.NewTestArrayRealm()
	var tbl heap.LargeStringTableForTest
	const h = 0x123456789abcdef0

	// Two distinct WTF-8 strings (including lone-surrogate bytes \xed\xa0\x80 vs \xed\xa0\x81) under one hash.
	s1 := wtf8.String(strings.Repeat("a", 2048) + "\xed\xa0\x80")
	s2 := wtf8.String(strings.Repeat("a", 2048) + "\xed\xa0\x81")
	s3 := wtf8.String(strings.Repeat("a", 2048) + "\xed\xa0\x82")

	o2 := heap.NewLargeInternedObjectForTest(r, s2, false)
	var w1 weak.Pointer[heap.Object]
	var w1Backing weak.Pointer[byte]
	func() {
		o1 := heap.NewLargeInternedObjectForTest(r, s1, false)
		w1 = weak.Make(o1)
		w1Backing = heap.WeakStringBackingForTest(o1)
		tbl.AddHash(h, o1)
		tbl.AddHash(h, o2)

		if got := tbl.LookupHash(h, s1); got != o1 {
			t.Error("LookupHash(s1) did not return o1 on hash collision")
		}
		if got := tbl.LookupHash(h, s2); got != o2 {
			t.Error("LookupHash(s2) did not return o2 on hash collision")
		}
		if got := tbl.LookupHash(h, s3); got != nil {
			t.Error("LookupHash(s3) returned non-nil for absent colliding string")
		}
		if got := tbl.Count(); got != 2 {
			t.Errorf("Count() = %d, want 2", got)
		}
	}()

	for range 20 {
		runtime.GC()
		if w1.Value() == nil && w1Backing.Value() == nil {
			break
		}
	}
	if w1.Value() != nil || w1Backing.Value() != nil {
		t.Fatal("colliding dead entry did not release object and backing bytes")
	}
	if got := tbl.LookupHash(h, s1); got != nil {
		t.Error("LookupHash(s1) returned non-nil after o1 died")
	}
	if got := tbl.LookupHash(h, s2); got != o2 {
		t.Error("LookupHash(s2) lost live sibling after o1 died")
	}

	// Re-inserting s1 reuses the dead slot in place without growing count.
	o1b := heap.NewLargeInternedObjectForTest(r, s1, false)
	tbl.AddHash(h, o1b)
	if got := tbl.Count(); got != 2 {
		t.Errorf("Count() after in-place replacement = %d, want 2", got)
	}
	if got := tbl.LookupHash(h, s1); got != o1b {
		t.Error("LookupHash(s1) did not return replacement o1b")
	}
	if got := tbl.LookupHash(h, s2); got != o2 {
		t.Error("LookupHash(s2) did not return o2 after replacement")
	}

	// Dropping o1b and sweeping promotes o2 to only and shrinks count to 1.
	w1b := weak.Make(o1b)
	o1b = nil
	for range 20 {
		runtime.GC()
		if w1b.Value() == nil {
			break
		}
	}
	tbl.Sweep()
	if got := tbl.Count(); got != 1 {
		t.Errorf("Count() after sweeping o1b = %d, want 1", got)
	}
	if got := tbl.LookupHash(h, s2); got != o2 {
		t.Error("LookupHash(s2) failed after sweep promoted o2")
	}

	// Dropping o2 and sweeping deletes the empty bucket.
	w2 := weak.Make(o2)
	o2 = nil
	for range 20 {
		runtime.GC()
		if w2.Value() == nil {
			break
		}
	}
	tbl.Sweep()
	if got := tbl.Count(); got != 0 {
		t.Errorf("Count() after sweeping all entries = %d, want 0", got)
	}
	if got := tbl.BucketCount(); got != 0 {
		t.Errorf("BucketCount() after sweeping all entries = %d, want 0", got)
	}
}

func TestInternPromotesWeakToKept(t *testing.T) {
	for _, tc := range []struct {
		name string
		s    wtf8.String
	}{
		{
			name: "Regular",
			s:    wtf8.String("DurationFormat"),
		},
		{
			name: "Large",
			s:    wtf8.String("LazyBuiltinKey_" + strings.Repeat("K", 2048)),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := heap.NewTestArrayRealm()
			// Intern dynamically before StartBuiltins, then sweep so the entry is weak.
			orig := r.Intern(tc.s)
			heap.SyncStringTableEpochForTest(r)
			if heap.IsKeptForTest(orig) {
				t.Fatal("dynamic string unexpectedly marked kept before StartBuiltins")
			}
			if heap.InternedIsStrongForTest(r, tc.s) {
				t.Fatal("dynamic string unexpectedly strong after sweep")
			}

			// Re-intern during lazy built-in initialization under keepNew.
			if !heap.SpaceStartBuiltins(r.Space) {
				t.Fatal("StartBuiltins returned false")
			}
			promoted := r.Intern(tc.s)
			heap.SpaceFinishBuiltins(r.Space)

			if promoted != orig {
				t.Error("Intern during StartBuiltins did not return existing interned object")
			}
			if !heap.IsKeptForTest(promoted) {
				t.Error("promoted string missing objKept")
			}
			if !heap.InternedIsStrongForTest(r, tc.s) {
				t.Error("promoted string not stored as strong reference")
			}

			// Drop local references, sweep and GC; the string must stay alive with identical pointer.
			origWeak := weak.Make(orig)
			orig = nil
			promoted = nil
			heap.SyncStringTableEpochForTest(r)
			for range 10 {
				runtime.GC()
			}
			heap.SyncStringTableEpochForTest(r)
			for range 10 {
				runtime.GC()
			}
			if origWeak.Value() == nil {
				t.Fatal("promoted kept string was collected after GC and sweep")
			}
			if got := r.Intern(tc.s); got != origWeak.Value() {
				t.Error("re-interning promoted string returned different object pointer")
			}
			runtime.KeepAlive(r)
		})
	}
}

func TestDeleteElementAdversarialOrderSparsifies(t *testing.T) {
	r := heap.NewTestArrayRealm()
	const n = 500000
	vals := make([]heap.Value, n)
	for i := range vals {
		vals[i] = heap.Number(float64(i))
	}
	arr := r.NewArray(vals)
	weakBacking := heap.WeakElemsBackingForTest(arr)
	if weakBacking.Value() == nil {
		t.Fatal("expected dense elems backing slice")
	}

	// Adversarial order: delete all even indices first, then odd indices until sparsified.
	for i := uint32(0); i < n; i += 2 {
		if elemsLen, _ := heap.ElemsLenAndSparseForTest(arr); int(i) < elemsLen {
			if !heap.RealmDeleteElement(r, arr, i) {
				t.Fatalf("DeleteElement(%d) failed", i)
			}
		} else {
			break
		}
	}
	for i := uint32(1); i < n; i += 2 {
		if elemsLen, _ := heap.ElemsLenAndSparseForTest(arr); int(i) < elemsLen {
			if !heap.RealmDeleteElement(r, arr, i) {
				t.Fatalf("DeleteElement(%d) failed", i)
			}
		} else {
			break
		}
	}

	elemsLen, sparse := heap.ElemsLenAndSparseForTest(arr)
	if elemsLen != 0 || !sparse {
		t.Errorf("after deleting all elements: elemsLen=%d sparse=%v, want 0, true", elemsLen, sparse)
	}
	for range 20 {
		runtime.GC()
		if weakBacking.Value() == nil {
			break
		}
	}
	if weakBacking.Value() != nil {
		t.Error("backing dense elems slice was not released after adversarial-order deletion")
	}
	runtime.KeepAlive(arr)
}

func TestSparseIndexCacheShrinksIndices(t *testing.T) {
	r := heap.NewTestArrayRealm()
	big := r.NewArray(nil)
	for i := range uint32(6000) {
		heap.RealmAddIndex(r, big, 1000000+i*100, heap.Number(float64(i)), heap.FlagsData)
	}
	if n := heap.ListSparseIndicesForTest(r, big); n != 6000 {
		t.Fatalf("big sparse indices = %d, want 6000", n)
	}
	if capBefore := heap.SparseIndicesCapForTest(r); capBefore < 6000 {
		t.Fatalf("cap before shrink = %d, want >= 6000", capBefore)
	}

	// Fill all LRU cache slots with small sparse arrays to evict big.
	for i := range heap.SparseIndexCacheSlotsForTest {
		small := r.NewArray(nil)
		heap.RealmAddIndex(r, small, uint32(1000000+i), heap.Number(1), heap.FlagsData)
		if n := heap.ListSparseIndicesForTest(r, small); n != 1 {
			t.Fatalf("small[%d] sparse indices = %d, want 1", i, n)
		}
	}
	if capAfter := heap.SparseIndicesCapForTest(r); capAfter > 4096 {
		t.Errorf("sparseIndexCache.indices cap after small arrays = %d, want <= 4096", capAfter)
	}
}

func TestSparseIndexCacheNoThrashAndSkipsEmpty(t *testing.T) {
	r := heap.NewTestArrayRealm()
	sp := r.Space

	// 16 alternating sparse arrays (> old 8-slot limit) must all stay cached without thrashing.
	const numArrays = 16
	arrays := make([]*heap.Object, numArrays)
	for i := range numArrays {
		a := r.NewArray(nil)
		for j := range uint32(16) {
			heap.RealmAddIndex(r, a, 100000+uint32(i)*1000+j*10, heap.Number(float64(j)), heap.FlagsData)
		}
		arrays[i] = a
	}
	for range 3 {
		for _, a := range arrays {
			if n := heap.ListSparseIndicesForTest(r, a); n != 16 {
				t.Fatalf("sparse indices = %d, want 16", n)
			}
		}
	}
	for i, a := range arrays {
		if !heap.SparseIndexCacheHasShapeForTest(sp, heap.ObjectShape(a)) {
			t.Errorf("array %d shape was evicted from sparseIndexCache", i)
		}
	}

	// Empty shapes and non-empty shapes with zero large indices (e.g. a 7-level class prototype
	// chain) must not occupy slots in largeIndexCache.
	ctorKey := r.Intern("constructor")
	proto := r.NewObjectFromProperties(nil, nil)
	for range 7 {
		next := heap.NewObject(heap.RealmShapeFor(r, proto))
		heap.SpaceAdd(sp, next, ctorKey, heap.Number(1), heap.FlagsData)
		proto = next
	}
	for h := proto; h != nil; h = heap.ObjectShape(h).Proto() {
		if _, ok := heap.LargeIndexCacheNextGEForTest(sp, h, 1<<32); ok {
			t.Errorf("unexpected large index in empty prototype chain")
		}
	}
	if got := heap.LargeIndexCacheCountForTest(sp); got != 0 {
		t.Errorf("largeIndexCache count after empty prototype walk = %d, want 0", got)
	}
}

func TestSymbolRegistryEmptyLargeSkipsHash(t *testing.T) {
	r := heap.NewTestArrayRealm()
	sp := r.Space
	heap.SpaceInitPrimitiveShapes(sp)

	largeKey := wtf8.String(strings.Repeat("s", poll.Chunk+1))
	func() {
		sym := sp.RegisteredSymbol(largeKey)
		if sym == nil {
			t.Fatal("RegisteredSymbol returned nil")
		}
	}()

	// Sweep the dropped large symbol so symbolRegistry.large becomes empty.
	for range 20 {
		runtime.GC()
		heap.SpaceSweepStale(sp, poll.Noop{})
		if heap.SymbolRegistryCountForTest(r) == 0 {
			break
		}
	}
	if got := heap.SymbolRegistryCountForTest(r); got != 0 {
		t.Fatalf("symbolRegistry count after sweep = %d, want 0", got)
	}

	// KeyForSymbol on an unregistered large symbol must not re-hash the string.
	unregistered := sp.NewSymbol(wtf8.String(strings.Repeat("u", poll.Chunk+1)), true)
	heap.PollerStartPollWatchdog(&sp.Poller, 0, nil)
	if _, ok := sp.KeyForSymbol(unregistered); ok {
		t.Error("KeyForSymbol unexpectedly found unregistered symbol")
	}
	if polls, _ := heap.PollerStopPollWatchdog(&sp.Poller); polls != 0 {
		t.Errorf("KeyForSymbol polled %d times on empty large symbol table, want 0", polls)
	}
}

func TestLargeKeyLookupPolls(t *testing.T) {
	r := heap.NewTestArrayRealm()
	heap.SpaceInitPrimitiveShapes(r.Space)
	key := wtf8.String(strings.Repeat("k", poll.Chunk+1))
	interned := heap.RealmInternString(r, nil, key)
	var polls int
	if got := heap.RealmInternString(r, poll.Func(func() { polls++ }), key); got != interned {
		t.Error("InternString lost the interned key")
	}
	if polls < 2 {
		t.Errorf("InternString polled %d times, want polls during hashing and comparison", polls)
	}

	sym := r.RegisteredSymbol(key)
	heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
	if got := r.RegisteredSymbol(key); got != sym {
		t.Error("RegisteredSymbol returned a different symbol")
	}
	if n, _ := heap.PollerStopPollWatchdog(&r.Space.Poller); n < 2 {
		t.Errorf("RegisteredSymbol polled %d times, want polls during hashing and comparison", n)
	}
	heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
	if got, ok := r.KeyForSymbol(sym); !ok || got != key {
		t.Error("KeyForSymbol lost the large key")
	}
	if n, _ := heap.PollerStopPollWatchdog(&r.Space.Poller); n < 2 {
		t.Errorf("KeyForSymbol polled %d times, want polls during hashing and comparison", n)
	}
}

func TestSymbolRegistryEmptyLargeSkipsHashing(t *testing.T) {
	r := heap.NewTestArrayRealm()
	heap.SpaceInitPrimitiveShapes(r.Space)
	largeDesc := wtf8.String(strings.Repeat("x", poll.Chunk+1))
	sym := r.NewSymbol(largeDesc, true)

	heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
	if _, ok := r.KeyForSymbol(sym); ok {
		t.Error("KeyForSymbol unexpectedly found unregistered symbol")
	}
	if !r.CanBeHeldWeakly(heap.ObjectValue(sym)) {
		t.Error("CanBeHeldWeakly rejected unregistered symbol")
	}
	if n, _ := heap.PollerStopPollWatchdog(&r.Space.Poller); n != 0 {
		t.Errorf("empty large symbol registry polled %d times, want 0", n)
	}
}

func TestSymbolRegistryReclaimsUnreachableSymbols(t *testing.T) {
	r := heap.NewTestArrayRealm()
	heap.SpaceInitPrimitiveShapes(r.Space)

	// Keep one registered symbol alive across GC cycles and verify KeyForSymbol / CanBeHeldWeakly.
	liveKey := wtf8.String("live_registered_symbol")
	liveSym := r.RegisteredSymbol(liveKey)

	const count = 50
	weakSyms := make([]weak.Pointer[heap.Object], count)
	weakBytes := make([]weak.Pointer[byte], count)
	pad := strings.Repeat("s", 1<<20)
	func() {
		for i := range count {
			key := wtf8.String(fmt.Sprintf("%04d_%s", i, pad))
			sym := r.RegisteredSymbol(key)
			weakSyms[i] = weak.Make(sym)
			weakBytes[i] = heap.WeakStringBackingForTest(sym)
		}
	}()

	var aliveSyms, aliveBytes int
	for range 20 {
		runtime.GC()
		aliveSyms, aliveBytes = 0, 0
		for i := range count {
			if weakSyms[i].Value() != nil {
				aliveSyms++
			}
			if weakBytes[i].Value() != nil {
				aliveBytes++
			}
		}
		if aliveSyms == 0 && aliveBytes == 0 {
			break
		}
	}
	// Ensure at least two GC cycles have elapsed for the 2-cycle sweep guard.
	runtime.GC()
	heap.SpaceSweepStale(r.Space, nil)
	if got := heap.SymbolRegistryCountForTest(r); got != 1 {
		t.Errorf("symbolRegistry entry count = %d, want 1 (only live symbol)", got)
	}
	if aliveSyms != 0 || aliveBytes != 0 {
		t.Errorf("unreachable registered symbols retained: syms=%d bytes=%d, want 0, 0", aliveSyms, aliveBytes)
	}

	// Live registered symbol must still be recognized by KeyForSymbol and rejected by CanBeHeldWeakly.
	if k, ok := r.KeyForSymbol(liveSym); !ok || k != liveKey {
		t.Errorf("KeyForSymbol(liveSym) = (%q, %v), want (%q, true)", k, ok, liveKey)
	}
	if r.CanBeHeldWeakly(heap.ObjectValue(liveSym)) {
		t.Error("CanBeHeldWeakly(liveSym) = true, want false for registered symbol")
	}
	if got := r.RegisteredSymbol(liveKey); got != liveSym {
		t.Error("RegisteredSymbol(liveKey) returned a different symbol while liveSym is alive")
	}
	runtime.KeepAlive(liveSym)
}

func TestWeakTableDeleteShrinksTables(t *testing.T) {
	r := heap.NewTestArrayRealm()
	heap.SpaceInitPrimitiveShapes(r.Space)

	t.Run("objectKeys", func(t *testing.T) {
		const n = 512
		first, table := heap.NewWeakTable(), heap.NewWeakTable()
		keys := newKeys(n)
		for _, k := range keys {
			first.Set(k, heap.Number(0))
			table.Set(k, heap.ObjectValue(heap.NewObject(nil)))
		}
		if room := heap.WeakTableKeysRoomForTest(table); room < n {
			t.Fatalf("room before deletes = %d, want >= %d", room, n)
		}
		for _, k := range keys {
			if !table.Delete(k) {
				t.Fatal("Delete returned false")
			}
		}
		if room := heap.WeakTableKeysRoomForTest(table); room > 64 {
			t.Errorf("weakTableKeys.room after bulk delete = %d, want <= 64", room)
		}
		runtime.KeepAlive(first)
		runtime.KeepAlive(keys)
	})

	t.Run("symbolKeysPrimValues", func(t *testing.T) {
		const n = 512
		first, table := heap.NewWeakTable(), heap.NewWeakTable()
		syms := make([]heap.Value, n)
		for i := range syms {
			syms[i] = heap.ObjectValue(r.NewSymbol(wtf8.String(fmt.Sprintf("sym%d", i)), true))
			first.Set(syms[i], heap.Number(0))
			table.Set(syms[i], heap.Number(float64(i)))
		}
		if slots := heap.WeakTablePrimSlotsLenForTest(table); slots <= 64 {
			t.Fatalf("prim slots before deletes = %d, want > 64", slots)
		}
		for _, k := range syms {
			if !table.Delete(k) {
				t.Fatal("Delete returned false")
			}
		}
		if slots := heap.WeakTablePrimSlotsLenForTest(table); slots > 64 {
			t.Errorf("weakPrims slots after deleting all symbol keys = %d, want <= 64", slots)
		}
		runtime.KeepAlive(first)
		runtime.KeepAlive(syms)
	})
}

func TestInternedShortKeysShrinkAfterGCAndSweepStale(t *testing.T) {
	r := heap.NewTestArrayRealm()
	heap.SpaceInitPrimitiveShapes(r.Space)
	const n = 50000
	func() {
		held := make([]*heap.Object, n)
		for i := range n {
			held[i] = r.Intern(wtf8.String(fmt.Sprintf("k%d", i)))
		}
		if got := heap.InternedCountForTest(r); got < n {
			t.Fatalf("interned count before GC = %d, want >= %d", got, n)
		}
		runtime.KeepAlive(held)
	}()
	for range 6 {
		runtime.GC()
		// A sweep can leave too few keys to check the GC epoch on every call.
		for range heap.IdleSweepInterval {
			heap.SpaceSweepStale(r.Space, nil)
		}
		if heap.InternedCountForTest(r) == 0 {
			break
		}
	}
	if got := heap.InternedCountForTest(r); got != 0 {
		t.Errorf("interned count after GC + SweepStale = %d, want 0", got)
	}
}

func TestSweptTablePutAfterFullSweep(t *testing.T) {
	const minSweep = 4
	var tbl heap.SweptTableForTest
	func() {
		// Allocate a slice larger than the tiny-allocator threshold so GC reliably collects it.
		vals := make([]int, 16)
		for i := range minSweep {
			vals[i] = i
			tbl.Put(i, &vals[i], minSweep, true)
		}
	}()
	for range 20 {
		runtime.GC()
		allDead := true
		for i := range minSweep {
			if tbl.Get(i) != nil {
				allDead = false
				break
			}
		}
		if allDead {
			break
		}
	}
	for i := range minSweep {
		if tbl.Get(i) != nil {
			t.Fatalf("entry %d was not collected before Put", i)
		}
	}
	live := 42
	tbl.Put(minSweep, &live, minSweep, true)
	if got := tbl.Get(minSweep); got != &live {
		t.Errorf("Get(%d) = %v, want %v", minSweep, got, &live)
	}
	runtime.KeepAlive(&live)
}

func TestSweptTablePeakShrinkAndEmptyRelease(t *testing.T) {
	t.Run("SweptTable_1_to_0", func(t *testing.T) {
		var tbl heap.SweptTableForTest
		func() {
			// Allocate a slice larger than the tiny-allocator threshold so GC reliably collects it.
			vals := make([]int, 16)
			tbl.Put(1, &vals[0], 64, true)
		}()
		for range 20 {
			runtime.GC()
			if tbl.Get(1) == nil {
				break
			}
		}
		tbl.Sweep()
		if !tbl.EntriesIsNil() {
			t.Error("sweptTable.entries is non-nil after 1 -> 0 sweep")
		}
		if got := tbl.Peak(); got != 0 {
			t.Errorf("sweptTable.peak = %d after empty sweep, want 0", got)
		}
	})

	t.Run("SweptTable_GradualDecay", func(t *testing.T) {
		var tbl heap.SweptTableForTest
		const total = 200
		const step = 40
		// Each batch is a separate allocation so releasing a batch lets GC collect it cleanly.
		batches := make([][]int, total/step)
		for b := range batches {
			batches[b] = make([]int, step)
			for j := range step {
				k := b*step + j
				tbl.Put(k, &batches[b][j], 1000, true)
			}
		}
		if got := tbl.Peak(); got != total {
			t.Fatalf("initial peak = %d, want %d", got, total)
		}
		// Release 40 entries per round (200 -> 160 -> 120 -> 80 -> 40).
		// Each step retains > 50% of the previous round, so shrinking requires peak tracking.
		for b := range 4 {
			batches[b] = nil
			for range 10 {
				runtime.GC()
				if tbl.Get(b*step) == nil {
					break
				}
			}
			tbl.Sweep()
		}
		if got := tbl.Peak(); got != step {
			t.Errorf("sweptTable.peak after gradual decay to %d = %d, want %d", step, got, step)
		}
		runtime.KeepAlive(batches)
	})

	t.Run("LargeStringTable_1_to_0_and_GradualDecay", func(t *testing.T) {
		r := heap.NewTestArrayRealm()
		pad := strings.Repeat("z", 1200)

		var small heap.LargeStringTableForTest
		var ref weak.Pointer[heap.Object]
		func() {
			o := heap.NewLargeInternedObjectForTest(r, wtf8.String("one"+pad), false)
			ref = weak.Make(o)
			small.AddHash(1, o)
		}()
		for range 20 {
			runtime.GC()
			if ref.Value() == nil {
				break
			}
		}
		small.Sweep()
		if !small.EntriesIsNil() {
			t.Error("largeStringTable.entries is non-nil after 1 -> 0 sweep")
		}
		if got := small.Peak(); got != 0 {
			t.Errorf("largeStringTable.peak = %d after empty sweep, want 0", got)
		}

		var tbl heap.LargeStringTableForTest
		const total = 200
		const step = 40
		batches := make([][]*heap.Object, total/step)
		refs := make([]weak.Pointer[heap.Object], total/step)
		for b := range batches {
			batches[b] = make([]*heap.Object, step)
			for j := range step {
				k := uint64(b*step + j + 1)
				o := heap.NewLargeInternedObjectForTest(r, wtf8.String(fmt.Sprintf("%d:%s", k, pad)), false)
				batches[b][j] = o
				tbl.AddHash(k, o)
			}
			refs[b] = weak.Make(batches[b][0])
		}
		for b := range 4 {
			batches[b] = nil
			for range 10 {
				runtime.GC()
				if refs[b].Value() == nil {
					break
				}
			}
			tbl.Sweep()
		}
		if got := tbl.Peak(); got != step {
			t.Errorf("largeStringTable.peak after gradual decay to %d = %d, want %d", step, got, step)
		}
		runtime.KeepAlive(batches)
	})
}

func TestSpaceSweepStalePolls(t *testing.T) {
	r := heap.NewTestArrayRealm()
	heap.SpaceInitPrimitiveShapes(r.Space)
	const n = poll.Interval + 1024
	held := make([]*heap.Object, n)
	for i := range n {
		held[i] = r.Intern(wtf8.String(fmt.Sprintf("poll_key_%d", i)))
	}
	runtime.GC()
	runtime.GC()
	var sentinel struct{}
	polls := 0
	func() {
		defer func() {
			if rec := recover(); rec != any(&sentinel) {
				t.Errorf("unexpected recover value = %v, want sentinel", rec)
			}
		}()
		heap.SpaceSweepStale(r.Space, poll.Func(func() {
			polls++
			panic(&sentinel)
		}))
		t.Error("SpaceSweepStale did not interrupt via poller")
	}()
	if polls == 0 {
		t.Error("poller was not called during SpaceSweepStale")
	}
	runtime.KeepAlive(held)
}

func runWithPollInterrupt(poller *heap.Poller, limit uint64, fn func()) (interrupted bool) {
	cause := errors.New("test poll interrupt")
	heap.PollerResetAllocDebt(poller)
	heap.PollerStartPollWatchdog(poller, limit, nil)
	heap.PollerSetInterruptCause(poller, &cause)
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(*heap.InterruptSignal); ok {
				interrupted = true
			} else {
				panic(r)
			}
		}
		heap.PollerStopPollWatchdog(poller)
		heap.PollerSetInterrupted(poller, false)
		heap.PollerSetInterruptCause(poller, nil)
		heap.PollerClearRaised(poller)
		heap.PollerResetAllocDebt(poller)
	}()
	fn()
	return false
}

func TestWeakTablePollInterruptConsistency(t *testing.T) {
	newSpaceKeys := func(r *heap.RealmPart, n int) []heap.Value {
		keys := make([]heap.Value, n)
		for i := range keys {
			keys[i] = heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r)))
		}
		return keys
	}

	t.Run("SetHeapToPrimAndDelete", func(t *testing.T) {
		for limit := uint64(1); limit <= 6; limit++ {
			r := heap.NewTestArrayRealm()
			first, table := heap.NewWeakTable(), heap.NewWeakTable()
			// Populate enough tracked keys so deleting most of them triggers a polled shrink in t.keys.
			const n = 2000
			keys := newSpaceKeys(r, n)
			for _, k := range keys {
				first.Set(k, heap.Number(0))
				table.Set(k, heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r))))
			}
			// Keep 1 + 499 keys (n/4 = 500), so removing one more makes len(entries) < room/4.
			for i := 500; i < n; i++ {
				table.Delete(keys[i])
			}
			target := keys[0]
			oldVal, ok := table.Get(target)
			if !ok {
				t.Fatalf("limit=%d: missing target before Set", limit)
			}

			// Transition target from heap value to primitive while t.keys is poised to shrink.
			runWithPollInterrupt(&r.Space.Poller, limit, func() {
				table.Set(target, heap.Number(42))
			})
			if err := heap.WeakTableConsistentForTest(table, keys[:500]); err != nil {
				t.Errorf("limit=%d after Set(heap->prim) interrupt: %v", limit, err)
			}
			if got, ok := table.Get(target); !ok || (!heap.SameValue(nil, got, oldVal) && !heap.SameValue(nil, got, heap.Number(42))) {
				t.Errorf("limit=%d: target value corrupted after Set interrupt: got (%v, %v)", limit, got, ok)
			}

			// Complete the transition with a clean poller and verify Delete also stays consistent on interrupt.
			table.Set(target, heap.Number(42))
			if err := heap.WeakTableConsistentForTest(table, keys[:500]); err != nil {
				t.Errorf("limit=%d after retry Set: %v", limit, err)
			}
			runWithPollInterrupt(&r.Space.Poller, limit, func() {
				table.Delete(keys[1])
			})
			if err := heap.WeakTableConsistentForTest(table, keys[:500]); err != nil {
				t.Errorf("limit=%d after Delete interrupt: %v", limit, err)
			}
			runtime.KeepAlive(first)
			runtime.KeepAlive(keys)
		}
	})

	t.Run("SetPrimToHeap", func(t *testing.T) {
		for limit := uint64(1); limit <= 6; limit++ {
			r := heap.NewTestArrayRealm()
			first, table := heap.NewWeakTable(), heap.NewWeakTable()
			// Populate enough secondary primitive entries so deleting one triggers a polled weakPrims.rebuild.
			const n = 2200
			keys := newSpaceKeys(r, n)
			for i, k := range keys {
				first.Set(k, heap.Number(0))
				table.Set(k, heap.Number(float64(i)))
			}
			// Delete enough entries so live is right at the oversized threshold.
			for i := 600; i < n; i++ {
				table.Delete(keys[i])
			}
			target := keys[0]
			newVal := heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r)))

			runWithPollInterrupt(&r.Space.Poller, limit, func() {
				table.Set(target, newVal)
			})
			if err := heap.WeakTableConsistentForTest(table, keys[:600]); err != nil {
				t.Errorf("limit=%d after Set(prim->heap) interrupt: %v", limit, err)
			}
			if got, ok := table.Get(target); !ok || (!heap.SameValue(nil, got, heap.Number(0)) && !heap.SameValue(nil, got, newVal)) {
				t.Errorf("limit=%d: target value corrupted after Set(prim->heap) interrupt: got (%v, %v)", limit, got, ok)
			}

			table.Set(target, newVal)
			if err := heap.WeakTableConsistentForTest(table, keys[:600]); err != nil {
				t.Errorf("limit=%d after retry Set(prim->heap): %v", limit, err)
			}
			runtime.KeepAlive(first)
			runtime.KeepAlive(keys)
		}
	})
}

func TestWeakTableSetNoShadingDeadFirstTable(t *testing.T) {
	cases := []struct {
		name      string
		deadHeap  bool
		livePrims bool
	}{
		{
			name:      "DeadHeapValue_LivePrim",
			deadHeap:  true,
			livePrims: true,
		},
		{
			name:      "DeadHeapValue_LiveHeap",
			deadHeap:  true,
			livePrims: false,
		},
		{
			name:      "DeadPrimValue_LivePrim",
			deadHeap:  false,
			livePrims: true,
		},
		{
			name:      "DeadPrimValue_LiveHeap",
			deadHeap:  false,
			livePrims: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := heap.NewTestArrayRealm()
			key := heap.ObjectValue(heap.NewObject(heap.RealmObjectShape(r)))
			live := heap.NewWeakTable()

			var deadTableRef weak.Pointer[heap.WeakTable]
			var deadValRef weak.Pointer[heap.Object]
			func() {
				dead := heap.NewWeakTable()
				deadTableRef = weak.Make(dead)
				if tc.deadHeap {
					obj := heap.NewObject(heap.RealmObjectShape(r))
					deadValRef = weak.Make(obj)
					dead.Set(key, heap.ObjectValue(obj))
				} else {
					dead.Set(key, heap.Number(123))
				}
			}()

			// Hammer live.Set(key, ...) while concurrent GC cycles run.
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

			var lastObj *heap.Object
			var lastNum float64
			for i := 0; cycles.Load() < 4; i++ {
				if tc.livePrims {
					lastNum = float64(i)
					live.Set(key, heap.Number(lastNum))
				} else {
					lastObj = heap.NewObject(heap.RealmObjectShape(r))
					live.Set(key, heap.ObjectValue(lastObj))
				}
				if i&63 == 0 {
					runtime.Gosched()
				}
			}
			stop.Store(true)
			wg.Wait()
			// Allow a final GC cycle for dead's cleanup to release deadVal when deadHeap is true.
			if tc.deadHeap && deadValRef.Value() != nil {
				for range 5 {
					runtime.GC()
					if deadValRef.Value() == nil {
						break
					}
					runtime.Gosched()
				}
			}

			if deadTableRef.Value() != nil || (tc.deadHeap && deadValRef.Value() != nil) {
				t.Errorf("dead firstTable (tableAlive=%v, valAlive=%v) was shaded by live WeakTable.Set",
					deadTableRef.Value() != nil, tc.deadHeap && deadValRef.Value() != nil)
			}

			got, ok := live.Get(key)
			if !ok {
				t.Fatalf("live.Get(key) returned ok=false")
			}
			if tc.livePrims {
				if got.Number() != lastNum {
					t.Errorf("live.Get(key) = %v, want %v", got.Number(), lastNum)
				}
			} else if heap.ValueRawObject(got) != lastObj {
				t.Errorf("live.Get(key) did not return last stored object")
			}
			if !live.Delete(key) {
				t.Error("live.Delete(key) = false, want true")
			}
			runtime.KeepAlive(key)
			runtime.KeepAlive(live)
		})
	}
}

func TestWeakTableSetOverflowNilPoller(t *testing.T) {
	t.Parallel()

	// A shapeless object has no space poller (objectPoller returns nil).
	k := heap.ObjectValue(heap.NewObject(nil))
	v1 := heap.ObjectValue(heap.NewObject(nil))
	v2 := heap.ObjectValue(heap.NewObject(nil))

	t1, t2 := heap.NewWeakTable(), heap.NewWeakTable()
	t1.Set(k, v1)
	// Setting a second table with a heap value overflows into weakExtra.rest.
	t2.Set(k, v2)

	if got, ok := t1.Get(k); !ok || heap.ValueRawObject(got) != heap.ValueRawObject(v1) {
		t.Errorf("t1.Get(k) = (%v, %v), want (%v, true)", got, ok, v1)
	}
	if got, ok := t2.Get(k); !ok || heap.ValueRawObject(got) != heap.ValueRawObject(v2) {
		t.Errorf("t2.Get(k) = (%v, %v), want (%v, true)", got, ok, v2)
	}
	runtime.KeepAlive(t1)
	runtime.KeepAlive(t2)
	runtime.KeepAlive(k)
}

func TestWeakTableKeysSweepNoShadingDeadValues(t *testing.T) {
	r := heap.NewTestArrayRealm()
	shape := heap.RealmObjectShape(r)
	wm := heap.NewWeakTable()

	// Deferring sweeps within the 2-GC-cycle window must raise sweepAt so inserts do not
	// repeatedly enter the sweep path on every insertion.
	const initial = 64
	initialKeys := make([]heap.Value, initial)
	for i := range initial {
		k := heap.ObjectValue(heap.NewObject(shape))
		initialKeys[i] = k
		wm.Set(k, heap.ObjectValue(heap.NewObject(shape)))
	}
	if got := heap.WeakTableKeysSweepAtForTest(wm); got < initial {
		t.Errorf("weakTableKeys.sweepAt after %d inserts = %d, want >= %d", initial, got, initial)
	}

	const deadCount = 32
	deadVals := make([]weak.Pointer[heap.Object], deadCount)
	func() {
		for i := range deadCount {
			k := heap.ObjectValue(heap.NewObject(shape))
			v := heap.NewObject(shape)
			wm.Set(k, heap.ObjectValue(v))
			deadVals[i] = weak.Make(v)
		}
	}()

	if runtime.GOARCH == "wasm" {
		for range 8 {
			runtime.GC()
			for range 64 {
				wm.Set(heap.ObjectValue(heap.NewObject(shape)), heap.ObjectValue(heap.NewObject(shape)))
			}
			allDead := true
			for _, ref := range deadVals {
				if ref.Value() != nil {
					allDead = false
					break
				}
			}
			if allDead {
				break
			}
		}
	} else {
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

		for i := 0; cycles.Load() < 6; i++ {
			wm.Set(heap.ObjectValue(heap.NewObject(shape)), heap.ObjectValue(heap.NewObject(shape)))
			if i&63 == 0 {
				runtime.Gosched()
			}
		}
		stop.Store(true)
		wg.Wait()
	}

	var alive int
	for _, ref := range deadVals {
		if ref.Value() != nil {
			alive++
		}
	}
	if alive != 0 {
		t.Errorf("%d of %d dead WeakMap values were shaded by weakTableKeys.sweep during churn", alive, deadCount)
	}

	runtime.KeepAlive(wm)
	runtime.KeepAlive(initialKeys)
}

func TestWeakPrimsRebuildNoShadingDeadKeys(t *testing.T) {
	r := heap.NewTestArrayRealm()
	shape := heap.RealmObjectShape(r)
	first, table := heap.NewWeakTable(), heap.NewWeakTable()

	// Grow table.prims past 2048 slots and create a deleted entry so both previous
	// grow-bypass conditions (len(slots) >= 2048 and deleted > 0) are active.
	const liveCount = 1600
	liveKeys := make([]heap.Value, liveCount)
	for i := range liveCount {
		k := heap.ObjectValue(heap.NewObject(shape))
		liveKeys[i] = k
		first.Set(k, heap.Number(0))
		table.Set(k, heap.Number(float64(i)))
	}
	delKey := heap.ObjectValue(heap.NewObject(shape))
	first.Set(delKey, heap.Number(0))
	table.Set(delKey, heap.Number(-1))
	table.Delete(delKey)
	if slots := heap.WeakTablePrimSlotsLenForTest(table); slots < 2048 {
		t.Fatalf("weakPrims slots = %d, want >= 2048", slots)
	}

	const deadCount = 32
	deadKeys := make([]weak.Pointer[heap.Object], deadCount)
	func() {
		for i := range deadCount {
			kObj := heap.NewObject(shape)
			k := heap.ObjectValue(kObj)
			first.Set(k, heap.Number(0))
			table.Set(k, heap.Number(float64(i)))
			deadKeys[i] = weak.Make(kObj)
		}
	}()

	if runtime.GOARCH == "wasm" {
		for range 8 {
			runtime.GC()
			for i := range 64 {
				k := heap.ObjectValue(heap.NewObject(shape))
				first.Set(k, heap.Number(0))
				table.Set(k, heap.Number(float64(i)))
			}
			allDead := true
			for _, ref := range deadKeys {
				if ref.Value() != nil {
					allDead = false
					break
				}
			}
			if allDead {
				break
			}
		}
	} else {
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

		for i := 0; cycles.Load() < 6; i++ {
			k := heap.ObjectValue(heap.NewObject(shape))
			first.Set(k, heap.Number(0))
			table.Set(k, heap.Number(float64(i)))
			if i&63 == 0 {
				runtime.Gosched()
			}
		}
		stop.Store(true)
		wg.Wait()
	}

	var alive int
	for _, ref := range deadKeys {
		if ref.Value() != nil {
			alive++
		}
	}
	if alive != 0 {
		t.Errorf("%d of %d dead weakPrims keys were shaded by weakPrims.rebuild during churn", alive, deadCount)
	}
	for i, k := range liveKeys {
		if got, ok := table.Get(k); !ok || got.Number() != float64(i) {
			t.Errorf("table.Get(liveKeys[%d]) = (%v, %v), want (%v, true)", i, got, ok, float64(i))
			break
		}
	}

	runtime.KeepAlive(first)
	runtime.KeepAlive(table)
	runtime.KeepAlive(liveKeys)
}

func TestLargeStringTableDefersSweepInSameEpochAndChargesAlloc(t *testing.T) {
	oldGC := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(oldGC)
	runtime.GC()

	r := heap.NewTestArrayRealm()
	heap.SpaceInitPrimitiveShapes(r.Space)
	pad := strings.Repeat("a", 1200)

	// Insert one large string, drop it, and run one GC cycle (< 2 cycles elapsed) so the dead
	// entry stays in the table unless largeStringSweep runs prematurely.
	var deadWeak weak.Pointer[heap.Object]
	func() {
		o := r.Intern(wtf8.String("dead_" + pad))
		deadWeak = weak.Make(o)
	}()
	ep0 := heap.LargeInternedEpochForTest(r)
	runtime.GC()
	if deadWeak.Value() != nil {
		t.Fatal("dead large interned string was not collected by GC")
	}

	// Interning > 200 distinct large strings within the same GC epoch must defer largeStringSweep
	// while advancing sweepAt, leaving the dead entry unswept and epoch unchanged.
	const count = 250
	live := make([]*heap.Object, count)
	for i := range count {
		live[i] = r.Intern(wtf8.String(fmt.Sprintf("%04d_%s", i, pad)))
	}
	if got := heap.LargeInternedCountForTest(r); got != count+1 {
		t.Errorf("large interned bucket count = %d, want %d (sweep should be deferred)", got, count+1)
	}
	if got := heap.LargeInternedEpochForTest(r); got != ep0 {
		t.Errorf("large interned epoch = %d, want %d (unchanged)", got, ep0)
	}
	if got := heap.LargeInternedSweepAtForTest(r); got < count+1 {
		t.Errorf("large interned sweepAt = %d, want >= %d", got, count+1)
	}
	runtime.KeepAlive(live)

	// Verify largeStringStoreHash charges allocation debt for both new map buckets and
	// hash-collision b.extra growth, as well as RegisteredSymbol churn.
	// On 32-bit targets each new bucket charges 28 bytes (uint64 key + 20-byte bucket),
	// so 4096 distinct inserts exceed poll.Interval (65536) on both 32-bit and 64-bit.
	var tbl heap.LargeStringTableForTest
	objs := make([]*heap.Object, 4096)
	for i := range objs {
		objs[i] = heap.NewLargeInternedObjectForTest(r, wtf8.String(fmt.Sprintf("k%04d_%s", i, pad)), false)
	}
	heap.PollerResetAllocDebt(&r.Space.Poller)
	heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
	for i, o := range objs {
		tbl.AddHashPolled(&r.Space.Poller, uint64(i+1), o)
	}
	if polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller); polls == 0 {
		t.Error("largeStringTable distinct-bucket inserts triggered 0 polls, want allocation debt polls")
	}

	var collTbl heap.LargeStringTableForTest
	heap.PollerResetAllocDebt(&r.Space.Poller)
	heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
	for _, o := range objs[:2048] {
		collTbl.AddHashPolled(&r.Space.Poller, 42, o)
	}
	if polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller); polls == 0 {
		t.Error("largeStringTable collision-chain growth triggered 0 polls, want allocation debt polls")
	}
	runtime.KeepAlive(objs)

	heap.PollerResetAllocDebt(&r.Space.Poller)
	heap.PollerStartPollWatchdog(&r.Space.Poller, 0, nil)
	syms := make([]*heap.Object, 2000)
	for i := range syms {
		syms[i] = r.RegisteredSymbol(wtf8.String(fmt.Sprintf("sym%04d_%s", i, pad)))
	}
	if polls, _ := heap.PollerStopPollWatchdog(&r.Space.Poller); polls == 0 {
		t.Error("RegisteredSymbol large-key inserts triggered 0 polls, want allocation debt polls")
	}
	runtime.KeepAlive(syms)
}

func TestLargeStringTableNoShadingDeadEntries(t *testing.T) {
	pad := strings.Repeat("x", 1200)
	for _, tc := range []struct {
		name   string
		insert func(r *heap.RealmPart, s wtf8.String) *heap.Object
	}{
		{
			name: "InternedStrings",
			insert: func(r *heap.RealmPart, s wtf8.String) *heap.Object {
				return r.Intern(s)
			},
		},
		{
			name: "RegisteredSymbols",
			insert: func(r *heap.RealmPart, s wtf8.String) *heap.Object {
				return r.RegisteredSymbol(s)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := heap.NewTestArrayRealm()
			heap.SpaceInitPrimitiveShapes(r.Space)

			// Seed past largeInternedMinSweep (64) so churn exercises threshold checks.
			const initial = 80
			initialLive := make([]*heap.Object, initial)
			for i := range initial {
				initialLive[i] = tc.insert(r, wtf8.String(fmt.Sprintf("live_%04d_%s", i, pad)))
			}

			const deadCount = 32
			deadRefs := make([]weak.Pointer[heap.Object], deadCount)
			func() {
				for i := range deadCount {
					o := tc.insert(r, wtf8.String(fmt.Sprintf("dead_%04d_%s", i, pad)))
					deadRefs[i] = weak.Make(o)
				}
			}()

			if runtime.GOARCH == "wasm" {
				for round := range 8 {
					runtime.GC()
					for i := range 64 {
						tc.insert(r, wtf8.String(fmt.Sprintf("churn_%d_%d_%s", round, i, pad)))
					}
					allDead := true
					for _, ref := range deadRefs {
						if ref.Value() != nil {
							allDead = false
							break
						}
					}
					if allDead {
						break
					}
				}
			} else {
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

				for i := 0; cycles.Load() < 6; i++ {
					tc.insert(r, wtf8.String(fmt.Sprintf("churn_%d_%s", i, pad)))
					if i&63 == 0 {
						runtime.Gosched()
					}
				}
				stop.Store(true)
				wg.Wait()
			}

			var alive int
			for _, ref := range deadRefs {
				if ref.Value() != nil {
					alive++
				}
			}
			if alive != 0 {
				t.Errorf("%d of %d dead %s were shaded by largeStringSweep during churn", alive, deadCount, tc.name)
			}
			runtime.KeepAlive(initialLive)
			runtime.KeepAlive(r)
		})
	}
}

func TestGCCyclesElapsedAtWrapAndUnderflow(t *testing.T) {
	tests := []struct {
		name      string
		lastEpoch uint32
		curEpoch  uint32
		want      bool
	}{
		{
			name:      "same epoch",
			lastEpoch: 5,
			curEpoch:  5,
			want:      false,
		},
		{
			name:      "one cycle elapsed",
			lastEpoch: 5,
			curEpoch:  6,
			want:      false,
		},
		{
			name:      "two cycles elapsed",
			lastEpoch: 5,
			curEpoch:  7,
			want:      true,
		},
		{
			name:      "stale curEpoch",
			lastEpoch: 5,
			curEpoch:  4,
			want:      false,
		},
		{
			name:      "wraparound one cycle",
			lastEpoch: math.MaxUint32,
			curEpoch:  0,
			want:      false,
		},
		{
			name:      "wraparound two cycles",
			lastEpoch: math.MaxUint32,
			curEpoch:  1,
			want:      true,
		},
		{
			name:      "wraparound stale snapshot",
			lastEpoch: 0,
			curEpoch:  math.MaxUint32,
			want:      false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := heap.GCCyclesElapsedAt(tc.lastEpoch, tc.curEpoch); got != tc.want {
				t.Errorf("GCCyclesElapsedAt(%d, %d) = %t, want %t", tc.lastEpoch, tc.curEpoch, got, tc.want)
			}
		})
	}
}

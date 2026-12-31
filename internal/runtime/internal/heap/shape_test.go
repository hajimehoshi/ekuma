// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap_test

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestTransitionAndDeletionShapesCollected(t *testing.T) {
	root := &heap.Shape{}
	k1 := heap.ValueRawObject(heap.Character('a'))
	k2 := heap.ValueRawObject(heap.Character('b'))
	k3 := heap.ValueRawObject(heap.Character('c'))

	var wOnly, wBranch, wDel weak.Pointer[heap.Shape]
	func() {
		// Single transition (only) and child chain.
		s1 := root.With(k1, heap.FlagsData)
		s12 := s1.With(k2, heap.FlagsData)
		wOnly = weak.Make(s12)

		// Small branch table (< transitionsMinSweep).
		s2 := root.With(k2, heap.FlagsData)
		s23 := s2.With(k3, heap.FlagsData)
		wBranch = weak.Make(s23)

		// Deletion cache on a live shape (s12 -> without k1).
		del := s12.Without(k1)
		wDel = weak.Make(del)
	}()

	for range 4 {
		runtime.GC()
		if wOnly.Value() == nil && wBranch.Value() == nil && wDel.Value() == nil {
			break
		}
	}
	runtime.KeepAlive(root)
	runtime.KeepAlive(k1)
	runtime.KeepAlive(k2)
	runtime.KeepAlive(k3)

	if wOnly.Value() != nil {
		t.Error("dead shape reachable only via transitionTable.only was not collected")
	}
	if wBranch.Value() != nil {
		t.Error("dead shape reachable only via small transitionTable.rest was not collected")
	}
	if wDel.Value() != nil {
		t.Error("dead shape reachable only via Shape.deletion was not collected")
	}
}

func TestTransCacheCollectedDuringHitLoop(t *testing.T) {
	var sp heap.Space
	hotRoot := heap.SpaceNewShape(&sp, nil, nil, heap.OrdinaryRoot)
	k1 := heap.ValueRawObject(heap.Character('a'))
	k2 := heap.ValueRawObject(heap.Character('b'))

	// Warm a hot transition that will be hit repeatedly.
	hotTarget := hotRoot.With(k1, heap.FlagsData)

	// Populate the transition cache with a dead prototype's transition.
	var deadWeak weak.Pointer[heap.Shape]
	func() {
		deadRoot := heap.SpaceNewShape(&sp, nil, nil, heap.OrdinaryRoot)
		s1 := deadRoot.With(k2, heap.FlagsData)
		// Hit once so s1 is inserted into Space.transCache.
		_ = deadRoot.With(k2, heap.FlagsData)
		deadWeak = weak.Make(s1)
	}()

	// Without calling ReleaseTransCache, run a hot loop of hits across GC cycles.
	for range 8 {
		runtime.GC()
		for range 8192 {
			if got := hotRoot.With(k1, heap.FlagsData); got != hotTarget {
				t.Fatalf("hotRoot.With returned unexpected shape")
			}
		}
		if deadWeak.Value() == nil {
			break
		}
	}
	runtime.KeepAlive(hotRoot)
	runtime.KeepAlive(hotTarget)
	runtime.KeepAlive(k1)
	runtime.KeepAlive(k2)
	runtime.KeepAlive(&sp)

	if deadWeak.Value() != nil {
		t.Error("dead shape cached in Space.transCache was not collected during a hot hit loop")
	}
}

var shapeSink *heap.Shape

func TestTransCacheChurnNoAlloc(t *testing.T) {
	var sp heap.Space
	root := heap.SpaceNewShape(&sp, nil, nil, heap.OrdinaryRoot)
	var keys [20]*heap.Object
	var targets [20]*heap.Shape
	for i := range keys {
		keys[i] = heap.ValueRawObject(heap.Character(byte('a' + i)))
		targets[i] = root.With(keys[i], heap.FlagsData)
	}
	var idx int
	// Run 64 churning puts per iteration so 2 allocs per 16 puts cannot round to 0.
	allocs := testing.AllocsPerRun(200, func() {
		for range 64 {
			k := keys[idx%len(keys)]
			idx++
			shapeSink = root.With(k, heap.FlagsData)
		}
	})
	runtime.KeepAlive(targets)
	if allocs != 0 {
		t.Errorf("64 churning Shape.With calls allocs = %v, want 0", allocs)
	}
}

func TestTransCacheCollectedDuringMissLoop(t *testing.T) {
	var sp heap.Space
	root := heap.SpaceNewShape(&sp, nil, nil, heap.OrdinaryRoot)
	hotRoot := heap.SpaceNewShape(&sp, nil, nil, heap.OrdinaryRoot)
	var keys [20]*heap.Object
	var targets [20]*heap.Shape
	for i := range keys {
		keys[i] = heap.ValueRawObject(heap.Character(byte('a' + i)))
		targets[i] = root.With(keys[i], heap.FlagsData)
	}
	hotTarget := hotRoot.With(keys[0], heap.FlagsData)

	var deadWeak weak.Pointer[heap.Shape]
	func() {
		deadRoot := heap.SpaceNewShape(&sp, nil, nil, heap.OrdinaryRoot)
		k := heap.ValueRawObject(heap.Character('z'))
		s1 := deadRoot.With(k, heap.FlagsData)
		_ = deadRoot.With(k, heap.FlagsData)
		deadWeak = weak.Make(s1)
	}()

	// Non-churning miss loop (8 hits per put) staying under 4096 hits so only the GC epoch check clears the dead entry.
	var n int
	for range 8 {
		runtime.GC()
		for range 40 {
			for range 8 {
				if hotRoot.With(keys[0], heap.FlagsData) != hotTarget {
					t.Fatal("unexpected shape")
				}
			}
			n++
			_ = root.With(keys[n%len(keys)], heap.FlagsData)
		}
		if deadWeak.Value() == nil {
			break
		}
	}
	runtime.KeepAlive(root)
	runtime.KeepAlive(hotRoot)
	runtime.KeepAlive(targets)
	runtime.KeepAlive(&sp)

	if deadWeak.Value() != nil {
		t.Error("dead shape cached in Space.transCache was not collected during a miss loop")
	}
}

var sliceValSink heap.Value

func TestSliceStringOwnedBacking(t *testing.T) {
	r := heap.NewTestArrayRealm()
	// Non-ASCII strings distinguish detaching (wtf8.Clone + textObject = 2 allocs) from sharing (1 alloc).
	large := r.NewOwnedString(wtf8.String(strings.Repeat("é", 8192))) // 16384 bytes (>= limits.MinDetachBackingBytes)
	midFromLarge := r.SliceString(large, large.String()[:6000])       // 6000 bytes (> 4096 and > 25% of 16384, shares large via stringMeta)
	if !heap.SharesStringBacking(large, midFromLarge) {
		t.Fatal("expected 6000B slice of 16384B string to share backing")
	}
	if smallFromLarge := r.SliceString(large, large.String()[:3000]); heap.SharesStringBacking(large, smallFromLarge) {
		t.Error("3000B slice (<= 4096B) of 16384B string unexpectedly shared backing")
	}
	midUnmarked := r.NewString(wtf8.String(strings.Repeat("é", 1000)))   // 2000 bytes, unknown backing
	midOwned := r.NewOwnedString(wtf8.String(strings.Repeat("é", 1000))) // 2000 bytes, owned backing
	midOwnedSlice := r.SliceString(midOwned, midOwned.String()[:1000])   // 1000 bytes, inherits owned backing

	if allocs := testing.AllocsPerRun(100, func() {
		sliceValSink = r.Substring(midOwned, 0, 50) // 100 bytes, shared from owned parent
	}); allocs != 1 {
		t.Errorf("Substring(owned 2000B, 100B) allocs = %v, want 1", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		sliceValSink = r.Substring(midOwnedSlice, 0, 50) // 100 bytes, shared from owned slice
	}); allocs != 1 {
		t.Errorf("Substring(owned-slice 1000B, 100B) allocs = %v, want 1", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		sliceValSink = r.Substring(midUnmarked, 0, 50) // 100 bytes, detached from unmarked parent
	}); allocs != 2 {
		t.Errorf("Substring(unmarked 2000B, 100B) allocs = %v, want 2", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		sliceValSink = r.Substring(midFromLarge, 0, 50) // 100 bytes, detached from large-sliced parent
	}); allocs != 2 {
		t.Errorf("Substring(sliced-from-large 2000B, 100B) allocs = %v, want 2", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		sliceValSink = r.SliceString(midOwned, midOwned.String()[:100])
	}); allocs != 1 {
		t.Errorf("SliceString(owned 2000B, 100B) allocs = %v, want 1", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		sliceValSink = r.SliceString(midUnmarked, midUnmarked.String()[:100])
	}); allocs != 2 {
		t.Errorf("SliceString(unmarked 2000B, 100B) allocs = %v, want 2", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		sliceValSink = r.SliceString(midFromLarge, midFromLarge.String()[:100])
	}); allocs != 2 {
		t.Errorf("SliceString(sliced-from-large 2000B, 100B) allocs = %v, want 2", allocs)
	}

	// ASCII branch: verify content and backing sharing deterministically.
	largeASCII := heap.RealmNewOwnedASCIIString(r, wtf8.String(strings.Repeat("a", 16384)))
	midASCIIFromLarge := r.SliceString(largeASCII, largeASCII.String()[:6000])
	if !heap.SharesStringBacking(largeASCII, midASCIIFromLarge) {
		t.Fatal("expected 6000B ASCII slice of 16384B string to share backing")
	}
	if smallASCIIFromLarge := r.SliceString(largeASCII, largeASCII.String()[:3000]); heap.SharesStringBacking(largeASCII, smallASCIIFromLarge) {
		t.Error("3000B ASCII slice (<= 4096B) of 16384B string unexpectedly shared backing")
	}
	midASCIIUnmarked := heap.RealmNewASCIIString(r, wtf8.String(strings.Repeat("a", 2000)))
	midASCIIOwned := heap.RealmNewOwnedASCIIString(r, wtf8.String(strings.Repeat("a", 2000)))
	midInterned := heap.ObjectValue(r.Intern(wtf8.String(strings.Repeat("b", 2000))))
	largeInterned := heap.ObjectValue(r.Intern(wtf8.String(strings.Repeat("c", 8192))))

	if got := r.SliceString(midASCIIOwned, midASCIIOwned.String()[:100]); !heap.SharesStringBacking(midASCIIOwned, got) {
		t.Error("ASCII SliceString(owned 2000B, 100B) did not share backing")
	}
	if got := r.Substring(midASCIIOwned, 0, 100); !heap.SharesStringBacking(midASCIIOwned, got) {
		t.Error("ASCII Substring(owned 2000B, 100B) did not share backing")
	}
	if got := r.SliceString(midInterned, midInterned.String()[:100]); !heap.SharesStringBacking(midInterned, got) {
		t.Error("ASCII SliceString(interned 2000B, 100B) did not share backing")
	}
	if got := r.SliceString(largeInterned, largeInterned.String()[:100]); heap.SharesStringBacking(largeInterned, got) {
		t.Error("ASCII SliceString(interned 8192B, 100B) unexpectedly shared backing")
	}
	if got := r.SliceString(midASCIIUnmarked, midASCIIUnmarked.String()[:100]); heap.SharesStringBacking(midASCIIUnmarked, got) {
		t.Error("ASCII SliceString(unmarked 2000B, 100B) unexpectedly shared backing")
	}
	if got := r.SliceString(midASCIIFromLarge, midASCIIFromLarge.String()[:100]); got.String() != wtf8.String(strings.Repeat("a", 100)) {
		t.Errorf("ASCII SliceString content mismatch: len = %d", len(got.String()))
	} else if heap.SharesStringBacking(largeASCII, got) {
		t.Error("ASCII SliceString(sliced-from-large 2000B, 100B) unexpectedly shared backing")
	}
	if got := r.Substring(midASCIIFromLarge, 0, 100); got.String() != wtf8.String(strings.Repeat("a", 100)) {
		t.Errorf("ASCII Substring content mismatch: len = %d", len(got.String()))
	} else if heap.SharesStringBacking(largeASCII, got) {
		t.Error("ASCII Substring(sliced-from-large 2000B, 100B) unexpectedly shared backing")
	}
}

func TestExtendTailASCIIClearsOwnedMark(t *testing.T) {
	r := heap.NewTestArrayRealm()
	sb := new(heap.StringBuf)
	sb.Grow(nil, 2048)
	sb.WriteString(nil, strings.Repeat("a", 2048))
	tail := heap.RealmNewTailString(r, sb, true)
	heap.ObjectMarkExclusive(heap.ValueRawObject(tail))
	if !heap.HasOwnedText(tail) {
		t.Fatal("initial 2048-byte tail should carry owned-text mark")
	}
	// Growing by 1 byte doubles sb's capacity to 4096 (>= limits.MinDetachBackingBytes) while length is 2049 (< 4096).
	ext, ok := heap.RealmExtendTailASCII(r, heap.ValueRawObject(tail), heap.RealmNewASCIIString(r, "b"), true)
	if !ok {
		t.Fatal("ExtendTailASCII returned false")
	}
	if heap.HasOwnedText(ext) {
		t.Error("ExtendTailASCII did not clear owned-text mark after room reached 4096")
	}
	if sub := r.SliceString(ext, ext.String()[10:160]); heap.SharesStringBacking(ext, sub) {
		t.Error("short slice of 4096-cap tail unexpectedly shared backing")
	}
}

// TestBranchingTransitionReleasesLargeStringBacking verifies that an ephemeral large string key
// used in a branching shape transition releases both its string object and backing bytes when
// the parent stays live and idle, while live keys and subsequent re-interning continue to work.
func TestBranchingTransitionReleasesLargeStringBacking(t *testing.T) {
	r := heap.NewTestArrayRealm()
	parent := heap.SpaceNewShape(r.Space, nil, r, heap.OrdinaryRoot)

	anchorKey := r.Intern("anchor")
	anchorChild := parent.With(anchorKey, heap.FlagsData)

	liveText := wtf8.String("live_" + strings.Repeat("L", 4096))
	liveKey := r.Intern(liveText)
	liveChild := parent.With(liveKey, heap.FlagsData)

	var wShape weak.Pointer[heap.Shape]
	var wKey weak.Pointer[heap.Object]
	var wBacking weak.Pointer[byte]
	func() {
		ephemText := wtf8.String("ephem_" + strings.Repeat("E", 4096))
		ephemKey := r.Intern(ephemText)
		ephemChild := parent.With(ephemKey, heap.FlagsData)
		wShape = weak.Make(ephemChild)
		wKey = weak.Make(ephemKey)
		wBacking = heap.WeakStringBackingForTest(ephemKey)
	}()

	for range 20 {
		runtime.GC()
		if wShape.Value() == nil && wKey.Value() == nil && wBacking.Value() == nil {
			break
		}
	}
	if wShape.Value() != nil {
		t.Error("dead branching child shape was not collected")
	}
	if wKey.Value() != nil {
		t.Error("dead large string key object was not collected")
	}
	if wBacking.Value() != nil {
		t.Error("dead large string backing bytes were not released while idle")
	}

	// Live branching transition still finds the same shape and respects flag distinctions.
	if got := parent.With(liveKey, heap.FlagsData); got != liveChild {
		t.Error("live large key did not reuse its existing shape transition")
	}
	if got := parent.With(liveKey, heap.FlagWritable); got == liveChild {
		t.Error("different flags unexpectedly reused the FlagsData transition")
	}
	if got := parent.With(anchorKey, heap.FlagsData); got != anchorChild {
		t.Error("anchor key did not reuse its existing shape transition")
	}

	// Reusing the collected large string's text works after collection.
	reusedText := wtf8.String("ephem_" + strings.Repeat("E", 4096))
	if got := heap.LookupInternedForTest(r, reusedText); got != nil {
		t.Error("lookup before re-interning returned non-nil for collected key")
	}
	reusedKey := r.Intern(reusedText)
	reusedChild := parent.With(reusedKey, heap.FlagsData)
	if got := parent.With(reusedKey, heap.FlagsData); got != reusedChild {
		t.Error("re-interned large key did not reuse its new shape transition")
	}
	if got := r.Intern(wtf8.String("ephem_" + strings.Repeat("E", 4096))); got != reusedKey {
		t.Error("re-interned large key did not preserve canonical identity")
	}

	runtime.KeepAlive(parent)
	runtime.KeepAlive(anchorChild)
	runtime.KeepAlive(liveChild)
	runtime.KeepAlive(reusedChild)
}

func TestLargeSliceProportionalDetach(t *testing.T) {
	r := heap.NewTestArrayRealm()
	const tenMiB = 10 << 20

	// (a) Direct slice of 300 bytes from a 10 MiB parent detaches immediately.
	big := heap.RealmNewOwnedASCIIString(r, wtf8.String(strings.Repeat("a", tenMiB)))
	sub := r.Substring(big, 0, 300)
	if len(sub.String()) != 300 {
		t.Fatalf("len(sub) = %d, want 300", len(sub.String()))
	}
	if heap.SharesStringBacking(big, sub) {
		t.Error("10 MiB Substring(0, 300) still shares backing with 10 MiB parent")
	}
	sub2 := r.SliceString(big, big.String()[:300])
	if heap.SharesStringBacking(big, sub2) {
		t.Error("10 MiB SliceString(0, 300) still shares backing with 10 MiB parent")
	}

	// (b) Gradual slicing releases the 10 MiB parent once <= 25% remains, in O(N) amortized time.
	s := big
	for len(s.String()) > 300 {
		n := len(s.String())
		step := min(4096, n-300)
		s = r.Substring(s, step, n)
	}
	if len(s.String()) != 300 {
		t.Fatalf("final len(s) = %d, want 300", len(s.String()))
	}
	if heap.SharesStringBacking(big, s) {
		t.Error("gradually sliced 10 MiB string still shares backing with 10 MiB parent")
	}
}

func TestSpaceSweepStaleSweepsShapeTransitions(t *testing.T) {
	r := heap.NewTestArrayRealm()
	parent := heap.SpaceNewShape(r.Space, nil, r, heap.OrdinaryRoot)
	anchorKey := r.Intern("anchor")
	anchorChild := parent.With(anchorKey, heap.FlagsData)

	const ephemeralCount = 1000
	var sampleWeak weak.Pointer[heap.Shape]
	func() {
		ephem := make([]*heap.Shape, ephemeralCount)
		for i := range ephemeralCount {
			k := r.Intern(wtf8.String(fmt.Sprintf("ephem_%d", i)))
			ephem[i] = parent.With(k, heap.FlagsData)
		}
		sampleWeak = weak.Make(ephem[ephemeralCount/2])
		runtime.KeepAlive(ephem)
	}()

	var deadParentWeak weak.Pointer[heap.Shape]
	func() {
		deadParent := heap.SpaceNewShape(r.Space, nil, r, heap.OrdinaryRoot)
		_ = deadParent.With(r.Intern("d1"), heap.FlagsData)
		_ = deadParent.With(r.Intern("d2"), heap.FlagsData)
		deadParentWeak = weak.Make(deadParent)
	}()

	for range 20 {
		runtime.GC()
		if sampleWeak.Value() == nil && deadParentWeak.Value() == nil {
			break
		}
	}
	// Ensure at least two GC cycles have elapsed for the 2-cycle sweep guard.
	runtime.GC()
	if sampleWeak.Value() != nil {
		t.Fatal("ephemeral child shape was not collected")
	}
	if deadParentWeak.Value() != nil {
		t.Error("dead parent shape was pinned by transition sweep tracking")
	}
	if !heap.SpaceNeedsSweep(r.Space) {
		t.Error("SpaceNeedsSweep = false with tracked shape transitions, want true")
	}

	heap.SpaceSweepStale(r.Space, nil)
	if got := parent.TransitionCount(); got != 1 {
		t.Errorf("parent.TransitionCount() after SpaceSweepStale = %d, want 1", got)
	}
	if got := parent.With(anchorKey, heap.FlagsData); got != anchorChild {
		t.Error("live anchor transition was lost after SpaceSweepStale")
	}

	runtime.KeepAlive(parent)
	runtime.KeepAlive(anchorChild)
}

func TestSpaceSweepStaleAfterBoundedTransitionSweep(t *testing.T) {
	r := heap.NewTestArrayRealm()
	parent := heap.SpaceNewShape(r.Space, nil, r, heap.OrdinaryRoot)
	anchorKey := r.Intern("anchor")
	anchorChild := parent.With(anchorKey, heap.FlagsData)

	const ephemeralCount = 1000
	var sampleWeak weak.Pointer[heap.Shape]
	func() {
		ephem := make([]*heap.Shape, ephemeralCount)
		for i := range ephemeralCount {
			k := r.Intern(wtf8.String(fmt.Sprintf("bounded_ephem_%d", i)))
			ephem[i] = parent.With(k, heap.FlagsData)
		}
		sampleWeak = weak.Make(ephem[ephemeralCount/2])
		runtime.KeepAlive(ephem)
	}()

	for range 20 {
		runtime.GC()
		if sampleWeak.Value() == nil {
			break
		}
	}
	if sampleWeak.Value() != nil {
		t.Fatal("ephemeral child shape was not collected")
	}
	// Ensure at least two completed GC cycles have elapsed since the last sweep so a long-key
	// insertion triggers a bounded partial sweep of parent.transitions.rest.
	runtime.GC()
	runtime.GC()

	longKey := r.NewSymbol(wtf8.String(strings.Repeat("L", 1200)+"_trigger"), true)
	longChild := parent.WithUnpolled(longKey, heap.FlagsData)
	if got := parent.TransitionCount(); got <= 2 {
		t.Fatalf("parent.TransitionCount() after bounded sweep = %d, want > 2", got)
	}

	// SpaceSweepStale in the same GC epoch must still perform a full sweep when the prior
	// sweep at that epoch was partial.
	heap.SpaceSweepStale(r.Space, nil)
	if got := parent.TransitionCount(); got != 2 {
		t.Errorf("parent.TransitionCount() after SpaceSweepStale = %d, want 2", got)
	}

	runtime.KeepAlive(parent)
	runtime.KeepAlive(anchorChild)
	runtime.KeepAlive(longKey)
	runtime.KeepAlive(longChild)
}

func TestRecordSamplePeakNoShadingDeadAncestorSample(t *testing.T) {
	r := heap.NewTestArrayRealm()
	root := heap.SpaceNewShape(r.Space, nil, r, heap.OrdinaryRoot)
	kA := r.Intern("a")
	kB := r.Intern("b")
	kC := r.Intern("c")

	s1 := root.With(kA, heap.FlagsData)
	s2 := s1.With(kB, heap.FlagsData)
	s3 := s2.With(kC, heap.FlagsData)

	// Make s1 record a sampled instance that immediately becomes unreachable.
	var deadRef weak.Pointer[heap.Object]
	func() {
		var sampled *heap.Object
		for range 256 {
			sampled = heap.NewInstance(s1)
		}
		deadRef = weak.Make(sampled)
	}()

	// Make root record a live sampled instance, then advance it past s1 to s2 so
	// deleting kC walks s2 -> s1 -> root in recordSamplePeak.
	var live *heap.Object
	for range 256 {
		live = heap.NewInstance(root)
	}
	heap.SpaceAdd(r.Space, live, kA, heap.Number(1), heap.FlagsData)
	heap.SpaceAdd(r.Space, live, kB, heap.Number(2), heap.FlagsData)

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
		heap.SpaceAdd(r.Space, live, kC, heap.Number(float64(i)), heap.FlagsData)
		if deleted, handled := heap.SpaceDeletePlainNamed(r.Space, live, kC); !deleted || !handled {
			stop.Store(true)
			wg.Wait()
			t.Fatalf("SpaceDeletePlainNamed(kC) = (%v, %v), want (true, true)", deleted, handled)
		}
		if i&63 == 0 {
			runtime.Gosched()
		}
	}
	stop.Store(true)
	wg.Wait()

	if deadRef.Value() != nil {
		t.Error("dead ancestor shape sample was shaded by recordSamplePeak")
	}

	runtime.KeepAlive(root)
	runtime.KeepAlive(s1)
	runtime.KeepAlive(s2)
	runtime.KeepAlive(s3)
	runtime.KeepAlive(live)
}

func TestCheckExtraSlotsNoShadingDeadTransitions(t *testing.T) {
	r := heap.NewTestArrayRealm()
	root := heap.SpaceNewShape(r.Space, nil, r, heap.OrdinaryRoot)

	// Keep one live transition so root.extraSlots remains > 0 across refreshes.
	liveSym := r.NewSymbol("live_transition", false)
	liveChild := root.With(liveSym, heap.FlagsData)

	// Ensure at least one completed GC cycle so the initial zero extraEpoch can advance.
	runtime.GC()
	for range 256 {
		_ = heap.NewInstance(root)
	}
	if got := heap.ShapeExtraEpochForTest(root); got == 0 {
		t.Error("root.extraEpoch = 0 after checkExtraSlots with extraSlots > 0, want non-zero")
	}

	var deadSymRef weak.Pointer[heap.Object]
	var deadShapeRef weak.Pointer[heap.Shape]
	func() {
		sym := r.NewSymbol("dead_transition", false)
		child := root.With(sym, heap.FlagsData)
		deadSymRef = weak.Make(sym)
		deadShapeRef = weak.Make(child)
	}()

	if runtime.GOARCH == "wasm" {
		for range 8 {
			runtime.GC()
			for range 512 {
				_ = heap.NewInstance(root)
			}
			if deadSymRef.Value() == nil && deadShapeRef.Value() == nil {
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
			_ = heap.NewInstance(root)
			if i&255 == 0 {
				runtime.Gosched()
			}
		}
		stop.Store(true)
		wg.Wait()
	}

	if deadShapeRef.Value() != nil || deadSymRef.Value() != nil {
		t.Errorf("dead transition was shaded by checkExtraSlots (shapeAlive=%v, symAlive=%v)",
			deadShapeRef.Value() != nil, deadSymRef.Value() != nil)
	}

	runtime.KeepAlive(root)
	runtime.KeepAlive(liveSym)
	runtime.KeepAlive(liveChild)
}

func TestLongKeyTransitionsNoShadingDeadSymbols(t *testing.T) {
	r := heap.NewTestArrayRealm()
	root := heap.SpaceNewShape(r.Space, nil, r, heap.OrdinaryRoot)

	// Keep > 256 live transitions so root.transitions.rest exceeds sweptTableBoundedSweepMax.
	const liveCount = 300
	liveSyms := make([]*heap.Object, liveCount)
	liveChildren := make([]*heap.Shape, liveCount)
	for i := range liveCount {
		liveSyms[i] = r.NewSymbol(wtf8.String(fmt.Sprintf("live_%d", i)), true)
		liveChildren[i] = root.With(liveSyms[i], heap.FlagsData)
	}

	// Advance two GC cycles and insert one long-description symbol to trigger a bounded sweep.
	// The bounded sweep must update root.transitions.rest.epoch so later long-key insertions
	// do not re-sweep on every insertion.
	beforeEpoch := heap.ShapeTransitionEpochForTest(root)
	for range 3 {
		runtime.GC()
	}
	longPrefix := strings.Repeat("L", 1200)
	probeSym := r.NewSymbol(wtf8.String(longPrefix+"_probe"), true)
	probeChild := root.With(probeSym, heap.FlagsData)
	afterEpoch := heap.ShapeTransitionEpochForTest(root)
	if afterEpoch == beforeEpoch || afterEpoch == 0 {
		t.Errorf("transition table epoch did not advance after bounded sweep: before=%d after=%d", beforeEpoch, afterEpoch)
	}

	var deadSymRef weak.Pointer[heap.Object]
	var deadShapeRef weak.Pointer[heap.Shape]
	func() {
		sym := r.NewSymbol(wtf8.String(longPrefix+"_dead"), true)
		child := root.With(sym, heap.FlagsData)
		deadSymRef = weak.Make(sym)
		deadShapeRef = weak.Make(child)
	}()

	if runtime.GOARCH == "wasm" {
		for round := range 8 {
			runtime.GC()
			for i := range 64 {
				sym := r.NewSymbol(wtf8.String(fmt.Sprintf("%s_w_%d_%d", longPrefix, round, i)), true)
				_ = root.With(sym, heap.FlagsData)
			}
			if deadSymRef.Value() == nil && deadShapeRef.Value() == nil {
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
			sym := r.NewSymbol(wtf8.String(fmt.Sprintf("%s_churn_%d", longPrefix, i)), true)
			_ = root.With(sym, heap.FlagsData)
			if i&31 == 0 {
				runtime.Gosched()
			}
		}
		stop.Store(true)
		wg.Wait()
	}

	if deadShapeRef.Value() != nil || deadSymRef.Value() != nil {
		t.Errorf("dead long-key transition was shaded under concurrent GC (shapeAlive=%v, symAlive=%v)",
			deadShapeRef.Value() != nil, deadSymRef.Value() != nil)
	}

	runtime.KeepAlive(root)
	runtime.KeepAlive(liveSyms)
	runtime.KeepAlive(liveChildren)
	runtime.KeepAlive(probeSym)
	runtime.KeepAlive(probeChild)
}

func TestPolledTransitionTableSweepsInline(t *testing.T) {
	r := heap.NewTestArrayRealm()
	root := heap.RealmObjectShape(r)

	// Keep one anchor transition alive so root's transition table stays in rest.
	anchorKey := r.Intern("anchor")
	anchorObj := heap.NewObject(root)
	heap.SpaceAdd(r.Space, anchorObj, anchorKey, heap.Number(1), heap.FlagsData)

	// Create many dead transitions through polled SpaceAdd with GC cycles in between,
	// without ever calling SpaceSweepStale.
	const rounds = 6
	const perRound = 500
	var firstDead weak.Pointer[heap.Shape]
	for round := range rounds {
		for i := range perRound {
			k := r.Intern(wtf8.String(fmt.Sprintf("dyn_%d_%d", round, i)))
			o := heap.NewObject(root)
			heap.SpaceAdd(r.Space, o, k, heap.Number(float64(i)), heap.FlagsData)
			if round == 0 && i == 0 {
				firstDead = weak.Make(heap.ObjectShape(o))
			}
		}
		for range 4 {
			runtime.GC()
		}
	}

	// One more polled SpaceAdd after GC should sweep dead entries inline.
	finalObj := heap.NewObject(root)
	heap.SpaceAdd(r.Space, finalObj, r.Intern("final_key"), heap.Number(0), heap.FlagsData)

	if firstDead.Value() != nil {
		t.Errorf("first dead transition shape was not collected")
	}
	if got := root.TransitionCount(); got > 2*perRound {
		t.Errorf("root.TransitionCount() = %d after %d polled SpaceAdd transitions, want <= %d (inline full sweep should reclaim dead transitions)", got, rounds*perRound, 2*perRound)
	}

	runtime.KeepAlive(anchorObj)
	runtime.KeepAlive(finalObj)
}

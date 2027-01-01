// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package collection_test

import (
	"math"
	"runtime"
	"slices"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/runtime/collection"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func TestAdvanceGenerationZeroRemLiveClearsAncestors(t *testing.T) {
	var tab collection.Table
	for i := range 24 {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	dormant := new(collection.Cursor)
	tab.StartWeak(nil, dormant)

	// Delete 16 entries from the back so G_0 is retired with live == 8 and non-empty removed,
	// held by a young weak link from t.gen.
	for i := 8; i < 24; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	weakRemoved := collection.WeakCursorGenRemoved(dormant)
	if weakRemoved.Value() == nil {
		t.Fatal("expected G_0.removed to be populated")
	}

	// Add 100 newer entries in t.gen, then delete all 8 surviving entries from G_0 plus enough
	// newer entries to trigger compaction while G_0 is still epoch-gated (remLive <= 0).
	for i := 100; i < 200; i++ {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	for i := range 8 {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	for i := 108; i < 200; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}

	if collection.HasGeneration(&tab) {
		t.Error("table retained t.gen after all predecessor entries were deleted")
	}
	if got := collection.GenerationRemovedLen(dormant); got != 0 {
		t.Errorf("GenerationRemovedLen(dormant) = %d, want 0", got)
	}
	if got := collection.GenerationChainLength(dormant); got != 1 {
		t.Errorf("GenerationChainLength(dormant) = %d, want 1", got)
	}

	// Even while dormant remains live, G_0's removed slice must be released and collectible.
	for range 10 {
		runtime.GC()
		if weakRemoved.Value() == nil {
			break
		}
	}
	if weakRemoved.Value() != nil {
		t.Error("G_0.removed was still retained after remLive <= 0 ancestor clear")
	}

	want := []float64{100, 101, 102, 103, 104, 105, 106, 107}
	if got := rest(&tab, dormant); !slices.Equal(got, want) {
		t.Errorf("dormant cursor keys = %v, want %v", got, want)
	}
	dormant.Release()
	runtime.KeepAlive(dormant)
}

func TestSweepRetiredClearsDeadWeakPrevOnHead(t *testing.T) {
	var tab collection.Table
	for i := range 32 {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}

	var weakG0Removed weak.Pointer[int32]
	func() {
		c0 := new(collection.Cursor)
		tab.StartWeak(nil, c0)
		for i := 16; i < 32; i++ {
			tab.Delete(nil, heap.Number(float64(i)))
		}
		weakG0Removed = collection.WeakPrevGenRemoved(&tab)
		if weakG0Removed.Value() == nil {
			t.Fatal("expected G_0.removed to be populated")
		}
	}()

	// Create a live weak cursor on G_1 and retire G_1 while G_0 is its weak predecessor.
	c1 := new(collection.Cursor)
	tab.StartWeak(nil, c1)
	for i := 100; i < 124; i++ {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	for i := 100; i < 124; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	weakG1Removed := collection.WeakCursorGenRemoved(c1)
	if weakG1Removed.Value() == nil {
		t.Fatal("expected G_1.removed to be populated")
	}

	// Collect G_0 and run a compaction so sweepRetired promotes G_1 to head and clears its dead
	// weak predecessor link.
	for range 6 {
		runtime.GC()
		runtime.GC()
		for i := 200; i < 224; i++ {
			tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
		}
		for i := 200; i < 224; i++ {
			tab.Delete(nil, heap.Number(float64(i)))
		}
		if weakG0Removed.Value() == nil && !collection.CursorGenHasPrev(c1) {
			break
		}
	}
	if weakG0Removed.Value() != nil {
		t.Error("G_0.removed was still retained after G_0's cursor became unreachable")
	}
	if collection.CursorGenHasPrev(c1) {
		t.Error("G_1 still retains a dead weak prev link after sweepRetired")
	}

	// Releasing c1 must detach G_1 and clear the retired chain immediately without another compaction.
	c1.Release()
	if collection.HasRetiredChain(&tab) {
		t.Error("t.gen still retains retired chain after releasing the last cursor on head")
	}
	for range 10 {
		runtime.GC()
		if weakG1Removed.Value() == nil {
			break
		}
	}
	if weakG1Removed.Value() != nil {
		t.Error("G_1.removed was still retained after releasing c1")
	}
	runtime.KeepAlive(&tab)
}

func TestOnRetiredCursorRemovedClearsRetiredChain(t *testing.T) {
	for _, useWeak := range []bool{false, true} {
		name := "strong"
		if useWeak {
			name = "weak"
		}
		t.Run(name, func(t *testing.T) {
			var tab collection.Table
			for i := range 32 {
				tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
			}
			c0 := new(collection.Cursor)
			if useWeak {
				tab.StartWeak(nil, c0)
			} else {
				*c0 = tab.Start()
			}
			for i := 8; i < 32; i++ {
				tab.Delete(nil, heap.Number(float64(i)))
			}
			weakRemoved := collection.WeakPrevGenRemoved(&tab)
			if weakRemoved.Value() == nil {
				t.Fatal("expected G_0.removed to be populated")
			}
			if !collection.HasRetiredChain(&tab) {
				t.Fatal("expected t.gen to retain retired chain before release")
			}

			// Releasing c0 without any subsequent compaction must clear the retired chain
			// and allow G_0 to be collected promptly.
			c0.Release()
			if collection.HasRetiredChain(&tab) {
				t.Error("t.gen still retains retired chain after releasing c0")
			}
			for range 10 {
				runtime.GC()
				if weakRemoved.Value() == nil {
					break
				}
			}
			if weakRemoved.Value() != nil {
				t.Error("retired generation was still retained after releasing its last cursor")
			}
			runtime.KeepAlive(&tab)
		})
	}
}

func TestCompactWithManyLiveIteratorsLinearWork(t *testing.T) {
	measure := func(rounds int) int {
		var tab collection.Table
		tab.Set(nil, heap.Number(0), heap.Number(0))
		cursors := make([]collection.Cursor, rounds)
		var p workChargerPoller
		for r := range rounds {
			cursors[r] = tab.Start()
			base := 1000 + r*16
			for i := range 16 {
				tab.Set(&p, heap.Number(float64(base+i)), heap.Number(float64(base+i)))
			}
			for i := range 16 {
				tab.Delete(&p, heap.Number(float64(base+i)))
			}
		}
		var total int
		for _, ch := range p.charges {
			total += ch
		}
		for i := range cursors {
			k, _, ok := tab.Next(nil, &cursors[i])
			if !ok || k.Number() != 0 {
				t.Fatalf("cursor %d Next = (%v, %t), want (0, true)", i, k, ok)
			}
			cursors[i].Release()
		}
		return total
	}

	small := measure(100)
	large := measure(400)
	// Linear scaling gives a ratio near 4x; O(N^2) chain scanning gives ~16x.
	if small == 0 {
		t.Fatal("expected non-zero poll work")
	}
	if large > small*7 {
		t.Errorf("compaction work scaled superlinearly with live iterators: 100 rounds=%d, 400 rounds=%d (ratio=%.2fx)", small, large, float64(large)/float64(small))
	}
}

func TestMergeRemovedFrontDeletionsSubquadratic(t *testing.T) {
	measure := func(initial int) int {
		var tab collection.Table
		for i := range initial {
			tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
		}
		dormant := tab.Start()
		// Keep only 50 live entries at the front so G_0.removed has initial-50 indices
		// while compaction itself stays O(50).
		const keepLive = 50
		for i := keepLive; i < initial; i++ {
			tab.Delete(nil, heap.Number(float64(i)))
		}

		const rounds = 45
		var p workChargerPoller
		nextFresh := initial
		for r := range rounds {
			// Delete 1 entry from the front (always index 0 in t.gen) and trigger compaction.
			tab.Delete(&p, heap.Number(float64(r)))
			need := tab.Size() + 8
			for j := range need {
				tab.Set(&p, heap.Number(float64(nextFresh+j)), heap.Number(float64(nextFresh+j)))
			}
			for j := range need {
				tab.Delete(&p, heap.Number(float64(nextFresh+j)))
			}
			nextFresh += need
		}

		var total int
		for _, ch := range p.charges {
			total += ch
		}

		// Verify exact remaining entries in insertion order.
		want := make([]float64, keepLive-rounds)
		for i := range want {
			want[i] = float64(rounds + i)
		}
		if got := rest(&tab, &dormant); !slices.Equal(got, want) {
			t.Fatalf("dormant cursor keys = %v, want %v", got, want)
		}
		dormant.Release()
		return total
	}

	small := measure(1000)
	large := measure(16000)
	if small == 0 {
		t.Fatal("expected non-zero poll work")
	}
	// Work across the 45 front-deletion compactions must be independent of the 16x larger
	// G_0.removed prefix; O(N^2) in-place shifting would scale ~16x.
	if large > small*3 {
		t.Errorf("mergeRemoved front-deletion work scaled with prefix size: initial=1000 work=%d, initial=16000 work=%d (ratio=%.2fx)", small, large, float64(large)/float64(small))
	}
}

func TestCollapseQueueInvariantWeakAndStrongTransitions(t *testing.T) {
	// Exercise the transition where a weak-only generation preceding a zero-cursor buffer node
	// loses its last cursor, promoting the buffer node's strongPrev link and requiring
	// collapse-queue synchronization under -tags=ekumavalidate.
	var tab collection.Table
	for i := range 24 {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	c0 := new(collection.Cursor)
	tab.StartWeak(nil, c0)

	// Retire G_0 (weak-only).
	for i := 8; i < 24; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	collection.ValidateGenerations(&tab)

	// Open c1 on G_1 (weak-only) and retire G_1.
	c1 := new(collection.Cursor)
	tab.StartWeak(nil, c1)
	for i := 100; i < 124; i++ {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	for i := 100; i < 124; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	collection.ValidateGenerations(&tab)

	// Trigger a compaction on G_2 without cursors while G_1 is epoch-gated, creating a
	// zero-cursor buffer node G_2 with weak prev G_1 and strongPrev from t.gen.
	for i := 200; i < 224; i++ {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	for i := 200; i < 224; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	collection.ValidateGenerations(&tab)

	// Release c1: G_1 becomes zero-cursor and G_2.strongPrev becomes G_1, so G_2 must be
	// enqueued in collapseHead immediately.
	c1.Release()
	collection.ValidateGenerations(&tab)

	// Trigger another compaction to drain collapseHead.
	for i := 300; i < 324; i++ {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	for i := 300; i < 324; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	collection.ValidateGenerations(&tab)

	want := []float64{0, 1, 2, 3, 4, 5, 6, 7}
	if got := rest(&tab, c0); !slices.Equal(got, want) {
		t.Errorf("c0 keys = %v, want %v", got, want)
	}
	c0.Release()
	collection.ValidateGenerations(&tab)

	// Also verify detaching a chain longer than maxReleaseDetach (20 zero-cursor nodes)
	// leaves the remainder queued in collapseHead and drains cleanly on the next compaction.
	var tab2 collection.Table
	tab2.Set(nil, heap.Number(0), heap.Number(0))
	const chainLen = 20
	cursors := make([]*collection.Cursor, chainLen)
	for i := range chainLen {
		c := new(collection.Cursor)
		tab2.StartWeak(nil, c)
		cursors[i] = c
		base := 1000 + i*16
		for j := range 16 {
			tab2.Set(nil, heap.Number(float64(base+j)), heap.Number(float64(base+j)))
		}
		for j := range 16 {
			tab2.Delete(nil, heap.Number(float64(base+j)))
		}
	}
	// Release c_1..c_{chainLen-1} first so they become zero-cursor nodes behind c_0.
	for i := 1; i < chainLen; i++ {
		cursors[i].Release()
		collection.ValidateGenerations(&tab2)
	}
	// Releasing c_0 detaches the head prefix and leaves any excess queued for collapsePending.
	cursors[0].Release()
	collection.ValidateGenerations(&tab2)

	// Trigger one compaction to drain the remaining queued head-less nodes.
	for j := range 16 {
		tab2.Set(nil, heap.Number(float64(5000+j)), heap.Number(float64(5000+j)))
	}
	for j := range 16 {
		tab2.Delete(nil, heap.Number(float64(5000+j)))
	}
	collection.ValidateGenerations(&tab2)
	if collection.HasGeneration(&tab2) {
		t.Error("tab2 still retains generation after draining long zero-cursor chain")
	}
}

func TestWeakCursorReleaseAlternatingOrderLinearWork(t *testing.T) {
	measure := func(pairs int) int {
		var tab collection.Table
		tab.Set(nil, heap.Number(0), heap.Number(0))
		n := pairs * 2
		cursors := make([]*collection.Cursor, n)
		var p workChargerPoller
		for i := range n {
			c := new(collection.Cursor)
			tab.StartWeak(&p, c)
			cursors[i] = c
			base := 1000 + i*16
			for j := range 16 {
				tab.Set(&p, heap.Number(float64(base+j)), heap.Number(float64(base+j)))
			}
			for j := range 16 {
				tab.Delete(&p, heap.Number(float64(base+j)))
			}
		}
		// Release in alternating (c_1, c_0, c_3, c_2, ...) order, which previously triggered
		// O(N^2) strongPrev promotion/demotion oscillation.
		for i := 0; i < n; i += 2 {
			cursors[i+1].Release()
			collection.ValidateGenerations(&tab)
			cursors[i].Release()
			collection.ValidateGenerations(&tab)
		}
		// Trigger one final compaction to drain any pending collapses.
		for j := range 16 {
			tab.Set(&p, heap.Number(float64(900000+j)), heap.Number(float64(900000+j)))
		}
		for j := range 16 {
			tab.Delete(&p, heap.Number(float64(900000+j)))
		}
		collection.ValidateGenerations(&tab)
		if collection.HasGeneration(&tab) {
			t.Error("table still retains generation after releasing all alternating weak cursors")
		}
		var total int
		for _, ch := range p.charges {
			total += ch
		}
		return total
	}

	small := measure(64)
	large := measure(256)
	if small == 0 {
		t.Fatal("expected non-zero poll work")
	}
	if large > small*7 {
		t.Errorf("alternating weak-cursor release work scaled superlinearly: 64 pairs=%d, 256 pairs=%d (ratio=%.2fx)", small, large, float64(large)/float64(small))
	}
}

func TestWeakGenLinkEpochWrapAndUnderflow(t *testing.T) {
	tests := []struct {
		name      string
		linkEpoch uint32
		curEpoch  uint32
		wantOK    bool
	}{
		{
			name:      "same epoch",
			linkEpoch: 10,
			curEpoch:  10,
			wantOK:    false,
		},
		{
			name:      "one cycle elapsed",
			linkEpoch: 10,
			curEpoch:  11,
			wantOK:    false,
		},
		{
			name:      "two cycles elapsed",
			linkEpoch: 10,
			curEpoch:  12,
			wantOK:    true,
		},
		{
			name:      "stale curEpoch underflow guard",
			linkEpoch: 10,
			curEpoch:  9,
			wantOK:    false,
		},
		{
			name:      "wraparound one cycle elapsed",
			linkEpoch: math.MaxUint32,
			curEpoch:  0,
			wantOK:    false,
		},
		{
			name:      "wraparound two cycles elapsed",
			linkEpoch: math.MaxUint32,
			curEpoch:  1,
			wantOK:    true,
		},
		{
			name:      "wraparound stale snapshot",
			linkEpoch: 0,
			curEpoch:  math.MaxUint32,
			wantOK:    false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := collection.WeakGenLinkProbe(tc.linkEpoch, tc.curEpoch); got != tc.wantOK {
				t.Errorf("WeakGenLinkProbe(%d, %d) = %t, want %t", tc.linkEpoch, tc.curEpoch, got, tc.wantOK)
			}
		})
	}
}

func TestSweepRetiredInteriorWhileHeadEpochGated(t *testing.T) {
	var tab collection.Table
	for i := range 24 {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	c0 := new(collection.Cursor)
	tab.StartWeak(nil, c0)

	// Retire G_0 and run a full sweep so retired[0] (G_0) has its epoch refreshed to the
	// current GC epoch and is epoch-gated on the next single GC cycle.
	for i := 8; i < 24; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	runtime.GC()
	runtime.GC()
	for i := 100; i < 124; i++ {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	for i := 100; i < 124; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	collection.ValidateGenerations(&tab)

	// Create and immediately drop several weak cursors across separate compactions in the same
	// epoch while c0 keeps G_0 alive.
	var weakDeadRemoved weak.Pointer[int32]
	func() {
		for r := range 6 {
			c := new(collection.Cursor)
			tab.StartWeak(nil, c)
			base := 1000 + r*32
			for i := range 24 {
				tab.Set(nil, heap.Number(float64(base+i)), heap.Number(float64(base+i)))
			}
			for i := range 24 {
				tab.Delete(nil, heap.Number(float64(base+i)))
			}
			if r == 4 {
				weakDeadRemoved = collection.WeakPrevGenRemoved(&tab)
			}
		}
	}()
	if weakDeadRemoved.Value() == nil {
		t.Fatal("expected dead interior generation removed slice to be populated")
	}

	// Advance by a single GC cycle so G_0 (retired[0]) is still epoch-gated, then trigger one
	// compaction. The interior sweep must collapse the dead generations behind G_0 without
	// waiting for G_0's 2-cycle gate.
	runtime.GC()
	for i := 5000; i < 5024; i++ {
		tab.Set(nil, heap.Number(float64(i)), heap.Number(float64(i)))
	}
	for i := 5000; i < 5024; i++ {
		tab.Delete(nil, heap.Number(float64(i)))
	}
	collection.ValidateGenerations(&tab)

	if got := collection.GenerationChainLength(c0); got > 3 {
		t.Errorf("GenerationChainLength(c0) after single-cycle interior sweep = %d, want <= 3", got)
	}

	for range 6 {
		runtime.GC()
		if weakDeadRemoved.Value() == nil {
			break
		}
	}
	if weakDeadRemoved.Value() != nil {
		t.Error("dead interior generation removed slice was still retained after interior sweep")
	}

	want := []float64{0, 1, 2, 3, 4, 5, 6, 7}
	if got := rest(&tab, c0); !slices.Equal(got, want) {
		t.Errorf("c0 keys = %v, want %v", got, want)
	}
	c0.Release()
	collection.ValidateGenerations(&tab)
}

func TestMergeRemovedOwnedShrinksExcessCapacity(t *testing.T) {
	removed := make([]int32, 512)
	for i := range removed {
		if i < 4 {
			removed[i] = int32(i)
		} else {
			removed[i] = int32(100 + i)
		}
	}
	gotLen, gotCap := collection.MergeRemovedOwnedForTest(nil, 10, removed)
	if gotLen != 4 {
		t.Errorf("MergeRemovedOwnedForTest len = %d, want 4", gotLen)
	}
	if gotCap >= cap(removed) {
		t.Errorf("MergeRemovedOwnedForTest cap = %d, want < %d", gotCap, cap(removed))
	}
}

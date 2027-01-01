// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package waiterlist_test

import (
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/waiterlist"
)

// TestCollectedWaiters checks that the waiters that only the lists refer to are collected, and
// that a sweep and RemoveFirst skip them.
func TestCollectedWaiters(t *testing.T) {
	// 40 waiters are added below. The first 32 of them fill the list to its first sweep.
	for _, c := range []struct {
		name string

		// dropAt is the number of the waiters that are added before the odd ones are collected.
		dropAt int
	}{
		{
			name:   "sweep",
			dropAt: 32,
		},
		{
			name:   "RemoveFirst",
			dropAt: 40,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			var lists waiterlist.Lists[int]
			var held []*waiterlist.Waiter[int]
			var dropped []weak.Pointer[waiterlist.Waiter[int]]
			add := func(i int) {
				w := &waiterlist.Waiter[int]{
					Data: i,
				}
				lists.Add(4, w)
				if i < c.dropAt && i%2 != 0 {
					dropped = append(dropped, weak.Make(w))
					return
				}
				held = append(held, w)
			}
			for i := range c.dropAt {
				add(i)
			}
			deadline := time.Now().Add(10 * time.Second)
			for slices.ContainsFunc(dropped, func(w weak.Pointer[waiterlist.Waiter[int]]) bool {
				return w.Value() != nil
			}) {
				if time.Now().After(deadline) {
					t.Fatal("the dropped waiters were not collected")
				}
				runtime.GC()
			}
			for i := c.dropAt; i < 40; i++ {
				add(i)
			}

			got := lists.RemoveFirst(4, 5)
			if lists.Remove(got[0]) {
				t.Error("Remove of a removed waiter: got true, want false")
			}
			// The waiters must be removed at their new positions.
			if !lists.Remove(held[8]) {
				t.Error("Remove: got false, want true")
			}
			got = append(got, lists.RemoveFirst(4, math.Inf(1))...)
			if want := slices.Delete(slices.Clone(held), 8, 9); !slices.Equal(got, want) {
				t.Errorf("got %d waiters, want %d others in their order", len(got), len(want))
			}
			runtime.KeepAlive(held)
		})
	}
}

func waitForCollected(t *testing.T, dropped []weak.Pointer[waiterlist.Waiter[int]]) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for slices.ContainsFunc(dropped, func(w weak.Pointer[waiterlist.Waiter[int]]) bool {
		return w.Value() != nil
	}) {
		if time.Now().After(deadline) {
			t.Fatal("the dropped waiters were not collected")
		}
		runtime.GC()
	}
}

func TestSweepReclaimsUntouchedIndicesAndCompactsMap(t *testing.T) {
	var lists waiterlist.Lists[int]
	var dropped []weak.Pointer[waiterlist.Waiter[int]]

	const n = 128
	for i := range n {
		w := &waiterlist.Waiter[int]{
			Data: i,
		}
		lists.Add(i*4, w)
		dropped = append(dropped, weak.Make(w))
	}
	if got := lists.Len(); got != n {
		t.Errorf("Len before GC = %d, want %d", got, n)
	}

	waitForCollected(t, dropped)

	// Sweep reclaims all untouched indices and resets the empty map to nil.
	lists.Sweep()
	if got := lists.Len(); got != 0 {
		t.Errorf("Len after Sweep = %d, want 0", got)
	}
	if lists.HasMap() {
		t.Error("HasMap after Sweep = true, want false")
	}
	if got := lists.Peak(); got != 0 {
		t.Errorf("Peak after Sweep = %d, want 0", got)
	}

	// Sparse survival compacts the map and reduces Peak.
	var kept []*waiterlist.Waiter[int]
	dropped = dropped[:0]
	for i := range n {
		w := &waiterlist.Waiter[int]{
			Data: i,
		}
		lists.Add(i*4, w)
		if i < 4 {
			kept = append(kept, w)
		} else {
			dropped = append(dropped, weak.Make(w))
		}
	}
	waitForCollected(t, dropped)
	lists.Sweep()
	if got := lists.Len(); got != len(kept) {
		t.Errorf("Len after sparse Sweep = %d, want %d", got, len(kept))
	}
	if got := lists.Peak(); got != len(kept) {
		t.Errorf("Peak after sparse Sweep = %d, want %d", got, len(kept))
	}
	runtime.KeepAlive(kept)
}

func TestAddAmortizedSweepReclaimsUntouchedIndices(t *testing.T) {
	var lists waiterlist.Lists[int]
	var dropped []weak.Pointer[waiterlist.Waiter[int]]

	const batch = 64
	for i := range batch {
		w := &waiterlist.Waiter[int]{
			Data: i,
		}
		lists.Add(i*4, w)
		dropped = append(dropped, weak.Make(w))
	}
	waitForCollected(t, dropped)

	// Adding one waiter after batch additions triggers the amortized full sweep.
	survivor := &waiterlist.Waiter[int]{
		Data: 999,
	}
	lists.Add(10000, survivor)
	if got := lists.Len(); got != 1 {
		t.Errorf("Len after amortized sweep = %d, want 1", got)
	}
	if !lists.Remove(survivor) {
		t.Error("Remove(survivor) = false, want true")
	}
	if lists.HasMap() {
		t.Error("HasMap after removing last waiter = true, want false")
	}
}

func TestSingleIndexPartialDrainCompacts(t *testing.T) {
	const n = 256

	t.Run("Remove", func(t *testing.T) {
		var lists waiterlist.Lists[int]
		waiters := make([]*waiterlist.Waiter[int], n)
		for i := range n {
			waiters[i] = &waiterlist.Waiter[int]{
				Data: i,
			}
			lists.Add(0, waiters[i])
		}
		for i := range n - 1 {
			if !lists.Remove(waiters[i]) {
				t.Fatalf("Remove(%d) = false, want true", i)
			}
		}
		if got := lists.ListBackingCap(0); got >= 64 {
			t.Errorf("ListBackingCap after Remove drain = %d, want < 64", got)
		}
		rem := lists.RemoveFirst(0, math.Inf(1))
		if len(rem) != 1 || rem[0] != waiters[n-1] {
			t.Errorf("remaining waiter = %v, want [%v]", rem, waiters[n-1])
		}
		runtime.KeepAlive(waiters)
		if lists.HasMap() {
			t.Error("HasMap after draining last waiter = true, want false")
		}
	})

	t.Run("RemoveFirst", func(t *testing.T) {
		var lists waiterlist.Lists[int]
		waiters := make([]*waiterlist.Waiter[int], n)
		for i := range n {
			waiters[i] = &waiterlist.Waiter[int]{
				Data: i,
			}
			lists.Add(0, waiters[i])
		}
		got := lists.RemoveFirst(0, n-1)
		if len(got) != n-1 {
			t.Errorf("RemoveFirst count = %d, want %d", len(got), n-1)
		}
		if gotCap := lists.ListBackingCap(0); gotCap >= 64 {
			t.Errorf("ListBackingCap after RemoveFirst partial drain = %d, want < 64", gotCap)
		}
		rem := lists.RemoveFirst(0, math.Inf(1))
		if len(rem) != 1 || rem[0] != waiters[n-1] {
			t.Errorf("remaining waiter = %v, want [%v]", rem, waiters[n-1])
		}
		runtime.KeepAlive(waiters)
		if lists.HasMap() {
			t.Error("HasMap after draining last waiter = true, want false")
		}
	})
}

func TestCompactZeroedTrimsLeadingAndTrailingZeros(t *testing.T) {
	const n = 256
	var lists waiterlist.Lists[int]
	waiters := make([]*waiterlist.Waiter[int], n)
	for i := range n {
		waiters[i] = &waiterlist.Waiter[int]{
			Data: i,
		}
		lists.Add(0, waiters[i])
	}
	// Remove everything except two live anchors at n/2 and n-1 so the span n/2
	// stays above backingCap/4 while listed*4 < backingCap triggers compactZeroed.
	for i := range n {
		if i == n/2 || i == n-1 {
			continue
		}
		if !lists.Remove(waiters[i]) {
			t.Fatalf("Remove(%d) = false, want true", i)
		}
	}
	if got := lists.ListEntriesLen(0); got > n-n/2 {
		t.Errorf("ListEntriesLen after removing leading half = %d, want <= %d", got, n-n/2)
	}
	// Removing the trailing anchor should trim trailing zeros down to the single remaining anchor.
	if !lists.Remove(waiters[n-1]) {
		t.Fatal("Remove(trailing anchor) = false, want true")
	}
	if got := lists.ListEntriesLen(0); got != 1 {
		t.Errorf("ListEntriesLen after removing trailing anchor = %d, want 1", got)
	}
	rem := lists.RemoveFirst(0, math.Inf(1))
	if len(rem) != 1 || rem[0] != waiters[n/2] {
		t.Errorf("remaining waiter = %v, want [%v]", rem, waiters[n/2])
	}
}

func TestAddNoShadingDeadWaiterDuringConcurrentGC(t *testing.T) {
	for _, tc := range []struct {
		name      string
		hammerIdx int
		useRemove bool
	}{
		{
			name:      "OtherIndex",
			hammerIdx: 1,
		},
		{
			name:      "SameIndex",
			hammerIdx: 0,
			useRemove: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lists waiterlist.Lists[int]
			var deadRef weak.Pointer[waiterlist.Waiter[int]]
			func() {
				w := &waiterlist.Waiter[int]{
					Data: 42,
				}
				lists.Add(0, w)
				deadRef = weak.Make(w)
			}()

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
				w := &waiterlist.Waiter[int]{
					Data: i,
				}
				lists.Add(tc.hammerIdx, w)
				if tc.useRemove {
					lists.Remove(w)
				} else {
					lists.RemoveFirst(tc.hammerIdx, 1)
				}
				if i&63 == 0 {
					runtime.Gosched()
				}
			}
			stop.Store(true)
			wg.Wait()

			if deadRef.Value() != nil {
				t.Errorf("%s: dead waiter on index 0 was shaded by repeated Add", tc.name)
			}
		})
	}
}

func TestHighWaterPeakDropsAfterRemoval(t *testing.T) {
	for _, useRemoveFirst := range []bool{false, true} {
		name := "Remove"
		if useRemoveFirst {
			name = "RemoveFirst"
		}
		t.Run(name, func(t *testing.T) {
			var lists waiterlist.Lists[int]
			const peak = 512
			waiters := make([]*waiterlist.Waiter[int], peak)
			for i := range peak {
				waiters[i] = &waiterlist.Waiter[int]{
					Data: i,
				}
				lists.Add(i*4, waiters[i])
			}
			// Sweep while all peak waiters are live so lastSweptTotal reaches peak.
			lists.Sweep()
			if got := lists.Len(); got != peak {
				t.Fatalf("Len after peak Sweep = %d, want %d", got, peak)
			}

			// Remove all peak waiters; lastSweptTotal must drop with them.
			for i := range peak {
				if useRemoveFirst {
					got := lists.RemoveFirst(i*4, 1)
					if len(got) != 1 || got[0] != waiters[i] {
						t.Fatalf("RemoveFirst(%d) = %v, want [%v]", i*4, got, waiters[i])
					}
				} else if !lists.Remove(waiters[i]) {
					t.Fatalf("Remove(%d) = false, want true", i)
				}
			}
			if got := lists.Len(); got != 0 {
				t.Fatalf("Len after removing peak = %d, want 0", got)
			}

			// Add a small batch of waiters that become dead and wait for GC.
			const batch = 64
			var dropped []weak.Pointer[waiterlist.Waiter[int]]
			for i := range batch {
				w := &waiterlist.Waiter[int]{
					Data: i,
				}
				lists.Add(10000+i*4, w)
				dropped = append(dropped, weak.Make(w))
			}
			waitForCollected(t, dropped)
			// Advance GC epoch by at least 2 cycles so Add's periodic full sweep is eligible.
			runtime.GC()
			runtime.GC()

			// One more Add should trigger the amortized full sweep (threshold 64, not 2*peak).
			survivor := &waiterlist.Waiter[int]{
				Data: 9999,
			}
			lists.Add(99999, survivor)
			if got := lists.Len(); got != 1 {
				t.Errorf("Len after amortized sweep = %d, want 1", got)
			}
			runtime.KeepAlive(survivor)
		})
	}
}

func TestRemoveThroughBudgetAndFIFO(t *testing.T) {
	var lists waiterlist.Lists[int]
	var held []*waiterlist.Waiter[int]
	var dropped []weak.Pointer[waiterlist.Waiter[int]]

	// Build a list with a run of dead waiters at the front followed by alternating live/dead waiters.
	for i := range 32 {
		w := &waiterlist.Waiter[int]{
			Data: i,
		}
		lists.Add(0, w)
		if i < 12 || i%2 == 1 {
			dropped = append(dropped, weak.Make(w))
		} else {
			held = append(held, w)
		}
	}
	cutoff := lists.Sequence()
	afterCutoff := &waiterlist.Waiter[int]{
		Data: 999,
	}
	lists.Add(0, afterCutoff)

	waitForCollected(t, dropped)

	// Drain in small inspection budgets (4 nodes per call); the first 3 calls inspect only dead
	// nodes and must report more == true without returning waiters or crossing cutoff.
	var got []*waiterlist.Waiter[int]
	steps := 0
	for {
		var more bool
		got, more = lists.RemoveThroughBudget(got, 0, math.Inf(1), cutoff, 4)
		steps++
		if !more {
			break
		}
		if steps > 100 {
			t.Fatalf("RemoveThroughBudget did not terminate after %d steps", steps)
		}
	}
	if steps < 4 {
		t.Errorf("steps = %d, want >= 4 (bounded inspection batches)", steps)
	}
	if !slices.Equal(got, held) {
		t.Errorf("got %d waiters, want %d in exact FIFO order", len(got), len(held))
	}
	// The waiter added after cutoff must remain in the list.
	rem := lists.RemoveFirst(0, math.Inf(1))
	if len(rem) != 1 || rem[0] != afterCutoff {
		t.Errorf("remaining = %v, want [%v]", rem, afterCutoff)
	}
	runtime.KeepAlive(held)
	runtime.KeepAlive(afterCutoff)
}

func TestLargeWaiterListFIFOAndIncrementalMaintenance(t *testing.T) {
	const n = 20_000
	var lists waiterlist.Lists[int]
	waiters := make([]*waiterlist.Waiter[int], n)
	for i := range n {
		waiters[i] = &waiterlist.Waiter[int]{
			Data: i,
		}
		lists.Add(0, waiters[i])
	}

	// Remove every even waiter in O(1) each; verify exact FIFO order of the remaining odd waiters.
	for i := 0; i < n; i += 2 {
		if !lists.Remove(waiters[i]) {
			t.Fatalf("Remove(%d) = false, want true", i)
		}
	}
	if got := lists.ListEntriesLen(0); got != n/2 {
		t.Errorf("ListEntriesLen = %d, want %d", got, n/2)
	}
	got := lists.RemoveFirst(0, math.Inf(1))
	runtime.KeepAlive(waiters)
	if len(got) != n/2 {
		t.Fatalf("RemoveFirst len = %d, want %d", len(got), n/2)
	}
	for i, w := range got {
		want := 2*i + 1
		if w.Data != want {
			t.Errorf("got[%d].Data = %d, want %d", i, w.Data, want)
			break
		}
	}
	if lists.HasMap() {
		t.Error("HasMap after full drain = true, want false")
	}

	// Verify incremental SweepStep finishes cleanly across many distinct indices.
	const indices = 2048
	var kept []*waiterlist.Waiter[int]
	var dropped []weak.Pointer[waiterlist.Waiter[int]]
	for i := range indices {
		w := &waiterlist.Waiter[int]{
			Data: i,
		}
		lists.Add(i*4, w)
		if i < 128 {
			kept = append(kept, w)
		} else {
			dropped = append(dropped, weak.Make(w))
		}
	}
	waitForCollected(t, dropped)
	lists.MarkNeedsSweep()
	steps := 0
	for !lists.SweepStep(64) {
		steps++
		if steps > indices {
			t.Fatalf("SweepStep did not finish after %d steps", steps)
		}
	}
	if steps < 10 {
		t.Errorf("SweepStep steps = %d, want >= 10 (incremental work)", steps)
	}
	if got := lists.Len(); got != len(kept) {
		t.Errorf("Len after incremental SweepStep = %d, want %d", got, len(kept))
	}
	runtime.KeepAlive(kept)
}

type allocCountingPoller struct {
	polls   int
	charged int
	total   int
}

func (p *allocCountingPoller) Poll() {
	p.polls++
}

func (p *allocCountingPoller) ChargeAlloc(bytes int) {
	p.charged += bytes
	p.total += bytes
	for p.charged >= poll.Interval {
		p.charged -= poll.Interval
		p.polls++
	}
}

func TestBeforeAddChargesAllocations(t *testing.T) {
	var p allocCountingPoller
	iters := poll.AllocLimit[uintptr]()
	for range iters {
		waiterlist.BeforeAdd[int](&p)
	}
	if p.total <= 0 {
		t.Errorf("total charged bytes = %d, want > 0", p.total)
	}
	if p.polls < 1 {
		t.Errorf("polls = %d, want >= 1 after %d BeforeAdd calls", p.polls, iters)
	}
}

func TestUnlinkLastSweepNodeUpdatesEpochAndResumesPeriodicSweeps(t *testing.T) {
	var lists waiterlist.Lists[int]
	// Add 65 live waiters so a single sweepStep(64) stops with sweepCur on the last node (w[64]).
	const n = 65
	waiters := make([]*waiterlist.Waiter[int], n)
	for i := range n {
		waiters[i] = &waiterlist.Waiter[int]{
			Data: i,
		}
		lists.Add(i*4, waiters[i])
	}

	// MarkNeedsSweep + Remove(waiters[64]) runs sweepStep(64) first (leaving sweepCur on
	// waiters[64]) and then unlinks waiters[64], completing the sweep inside unlinkNode.
	lists.MarkNeedsSweep()
	if !lists.Remove(waiters[n-1]) {
		t.Fatal("Remove(last waiter) = false, want true")
	}

	active, lastSweptTotal, lastSweepEpoch := lists.SweepState()
	if active {
		t.Error("sweep still active after unlinkNode removed last node")
	}
	if lastSweptTotal != n-1 {
		t.Errorf("lastSweptTotal = %d, want %d", lastSweptTotal, n-1)
	}
	if lastSweepEpoch == 0 {
		t.Error("lastSweepEpoch = 0, want > 0 after sweep completed in unlinkNode")
	}

	// Remove remaining live waiters, add a dead batch, advance 2 GC cycles, and verify periodic
	// sweep still triggers and reclaims the dead waiters.
	for i := range n - 1 {
		if !lists.Remove(waiters[i]) {
			t.Fatalf("Remove(%d) = false, want true", i)
		}
	}
	const batch = 64
	var dropped []weak.Pointer[waiterlist.Waiter[int]]
	for i := range batch {
		w := &waiterlist.Waiter[int]{
			Data: i,
		}
		lists.Add(10000+i*4, w)
		dropped = append(dropped, weak.Make(w))
	}
	waitForCollected(t, dropped)
	runtime.GC()
	runtime.GC()

	survivor := &waiterlist.Waiter[int]{
		Data: 9999,
	}
	lists.Add(99999, survivor)
	if got := lists.Len(); got != 1 {
		t.Errorf("Len after periodic sweep = %d, want 1", got)
	}
	runtime.KeepAlive(survivor)
}

func TestIndexMapPreservesCurPeakDuringIncrementalCompaction(t *testing.T) {
	var lists waiterlist.Lists[int]
	// Grow indexMap to 4096 distinct indices, then remove down to 1000 so incremental compaction
	// begins (1000 <= 4095/4 and > 64) with a large old map.
	const initial = 4096
	const keepOld = 1000
	oldWaiters := make([]*waiterlist.Waiter[int], initial)
	for i := range initial {
		oldWaiters[i] = &waiterlist.Waiter[int]{
			Data: i,
		}
		lists.Add(i*4, oldWaiters[i])
	}
	for i := keepOld; i < initial; i++ {
		if !lists.Remove(oldWaiters[i]) {
			t.Fatalf("Remove(%d) = false, want true", i)
		}
	}
	if !lists.IsCompacting() {
		t.Fatal("expected indexMap to be in incremental compaction")
	}

	// Grow cur by adding new indices while old is still non-empty, then abandon most of cur's
	// entries and reclaim them via SweepStep while old finishes draining.
	const extra = 32
	var curDropped []weak.Pointer[waiterlist.Waiter[int]]
	for i := range extra {
		w := &waiterlist.Waiter[int]{
			Data: i,
		}
		lists.Add(100000+i*4, w)
		curDropped = append(curDropped, weak.Make(w))
	}
	if !lists.IsCompacting() {
		t.Fatal("expected indexMap to still be compacting after adding extra indices")
	}

	// Drop all old waiters except 70 (> minCompactPeak=64, <= curPeak/4) so emptying old leaves
	// cur oversized; compactStep must immediately start a new incremental shrink pass on cur.
	const survivors = 70
	var oldDropped []weak.Pointer[waiterlist.Waiter[int]]
	for i := survivors; i < keepOld; i++ {
		oldDropped = append(oldDropped, weak.Make(oldWaiters[i]))
		oldWaiters[i] = nil
	}
	waitForCollected(t, curDropped)
	waitForCollected(t, oldDropped)

	// Unlink all dead waiters from both cur and old and drain old in one step. Emptying old must
	// preserve cur's high-water mark (> 4*survivors) rather than clobbering Peak to survivors, so
	// the next compactStep starts shrinking the oversized cur map.
	lists.MarkNeedsSweep()
	lists.SweepStep(initial)
	if got := lists.Len(); got != survivors {
		t.Errorf("Len after sweep = %d, want %d", got, survivors)
	}
	if lists.IsCompacting() {
		t.Fatal("expected old map to have emptied after SweepStep(initial)")
	}
	if got := lists.Peak(); got <= survivors*4 {
		t.Errorf("Peak after old emptied = %d, want > %d", got, survivors*4)
	}
	lists.SweepStep(16)
	if !lists.IsCompacting() {
		t.Fatalf("IsCompacting after triggering shrink of oversized cur = false (Peak=%d), want true", lists.Peak())
	}
	for !lists.SweepStep(64) {
	}
	if lists.IsCompacting() {
		t.Error("IsCompacting after finishing shrink = true, want false")
	}
	if got := lists.Peak(); got != survivors {
		t.Errorf("Peak after shrinking cur = %d, want %d", got, survivors)
	}
	runtime.KeepAlive(oldWaiters[:survivors])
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
			lastEpoch: 10,
			curEpoch:  10,
			want:      false,
		},
		{
			name:      "one cycle elapsed",
			lastEpoch: 10,
			curEpoch:  11,
			want:      false,
		},
		{
			name:      "two cycles elapsed",
			lastEpoch: 10,
			curEpoch:  12,
			want:      true,
		},
		{
			name:      "stale curEpoch",
			lastEpoch: 10,
			curEpoch:  9,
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
			if got := waiterlist.GCCyclesElapsedAt(tc.lastEpoch, tc.curEpoch); got != tc.want {
				t.Errorf("GCCyclesElapsedAt(%d, %d) = %t, want %t", tc.lastEpoch, tc.curEpoch, got, tc.want)
			}
		})
	}
}

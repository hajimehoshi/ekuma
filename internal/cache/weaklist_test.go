// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package cache_test

import (
	"runtime"
	"sync/atomic"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/cache"
)

type weakTestItem struct {
	id  int
	idx int
	_   [24]byte
}

func TestWeakListAddRemoveAndReuse(t *testing.T) {
	var l cache.WeakList[weakTestItem]

	// Sustained 2-item FIFO churn without GC must reuse slots in O(1) capacity.
	prev := &weakTestItem{
		id: 0,
	}
	prev.idx = l.Add(nil, prev)
	for i := 1; i <= 500; i++ {
		next := &weakTestItem{
			id: i,
		}
		next.idx = l.Add(nil, next)
		l.Remove(prev.idx)
		prev = next
	}

	active, length, capacity := l.Storage()
	if active != 1 {
		t.Errorf("Active() after FIFO churn = %d, want 1", active)
	}
	if length > 2 || capacity > 8 {
		t.Errorf("Storage() after FIFO churn = (len=%d, cap=%d), want len<=2, cap<=8", length, capacity)
	}

	// Removing the last entry releases the backing slice immediately.
	l.Remove(prev.idx)
	if active, length, capacity := l.Storage(); active != 0 || length != 0 || capacity != 0 {
		t.Errorf("Storage() after removing last item = (%d, %d, %d), want (0, 0, 0)", active, length, capacity)
	}
}

func TestWeakListForEachRetainAndShrink(t *testing.T) {
	var l cache.WeakList[weakTestItem]

	items := make([]*weakTestItem, 160)
	for i := range items {
		items[i] = &weakTestItem{
			id: i,
		}
		items[i].idx = l.Add(nil, items[i])
	}

	var visited int
	l.ForEach(nil, func(v *weakTestItem) {
		visited++
	})
	if visited != len(items) {
		t.Errorf("ForEach visited %d items, want %d", visited, len(items))
	}

	// Retain only items with id < 4; backing slice should shrink well below 160.
	l.Retain(nil, func(v *weakTestItem) bool {
		return v.id < 4
	})
	active, length, capacity := l.Storage()
	if active != 4 || length != 4 {
		t.Errorf("Storage() after Retain = (active=%d, len=%d, cap=%d), want active=4, len=4", active, length, capacity)
	}
	if capacity >= 160 {
		t.Errorf("backing capacity after Retain = %d, expected shrink below 160", capacity)
	}

	l.Clear()
	if active, length, capacity := l.Storage(); active != 0 || length != 0 || capacity != 0 {
		t.Errorf("Storage() after Clear = (%d, %d, %d), want (0, 0, 0)", active, length, capacity)
	}
	runtime.KeepAlive(items)
}

func TestWeakListGCReclaimAndCleanup(t *testing.T) {
	var l cache.WeakList[weakTestItem]
	var cleaned atomic.Int32
	var weakRefs []weak.Pointer[weakTestItem]

	for i := range 128 {
		it := &weakTestItem{
			id: i,
		}
		runtime.AddCleanup(it, func(c *atomic.Int32) {
			c.Add(1)
		}, &cleaned)
		weakRefs = append(weakRefs, weak.Make(it))
		l.Add(nil, it)
	}

	// Trigger multiple GC cycles so dropped items are reclaimed and epoch advances by >= 2.
	for range 4 {
		runtime.GC()
	}

	if l.HasLive(nil, nil) {
		t.Error("HasLive() = true after all items were dropped and GC'd, want false")
	}
	if active, length, capacity := l.Storage(); active != 0 || length != 0 || capacity != 0 {
		t.Errorf("Storage() after GC sweep = (%d, %d, %d), want (0, 0, 0)", active, length, capacity)
	}
	for i, wp := range weakRefs {
		if wp.Value() != nil {
			t.Errorf("weakRef[%d] still live after GC", i)
		}
	}
	if cleaned.Load() == 0 {
		t.Error("expected cleanup callbacks to run for reclaimed items")
	}
}

func TestWeakListAddShrinksAfterPostBurstGCWhenLenLessThanCap(t *testing.T) {
	var l cache.WeakList[weakTestItem]

	// Populate a burst with len < cap (3000 entries -> cap 4096).
	func() {
		items := make([]*weakTestItem, 3000)
		for i := range items {
			items[i] = &weakTestItem{
				id: i,
			}
			l.Add(nil, items[i])
		}
		// Force a sweep while all items are still live so addsSinceSweep starts at 0.
		l.HasLive(nil, nil)
		runtime.KeepAlive(items)
	}()

	_, lengthBefore, capBefore := l.Storage()
	if lengthBefore != 3000 || capBefore <= lengthBefore {
		t.Fatalf("unexpected pre-GC storage: len=%d, cap=%d", lengthBefore, capBefore)
	}

	for range 4 {
		runtime.GC()
	}

	// Subsequent Adds must sweep and shrink the backing slice within a bounded number of calls
	// without waiting for len to reach cap (4096 - 3000 = 1096).
	var live []*weakTestItem
	shrunk := false
	for i := range 900 {
		it := &weakTestItem{
			id: 10000 + i,
		}
		live = append(live, it)
		l.Add(nil, it)
		if _, _, capacity := l.Storage(); capacity < capBefore {
			shrunk = true
			break
		}
	}
	if !shrunk {
		active, length, capacity := l.Storage()
		t.Errorf("WeakList did not shrink after post-burst GC with len < cap: active=%d, len=%d, cap=%d (before cap=%d)", active, length, capacity, capBefore)
	}
	runtime.KeepAlive(live)
}

func TestWeakListRemoveWithShrinksWhileActivePositive(t *testing.T) {
	var l cache.WeakList[weakTestItem]
	keep := func(it *weakTestItem, idx int) bool {
		it.idx = idx
		return true
	}

	const total = 1024
	items := make([]*weakTestItem, total)
	for i := range items {
		items[i] = &weakTestItem{
			id: i,
		}
		items[i].idx = l.AddWith(nil, items[i], keep)
	}
	_, _, peakCap := l.Storage()
	if peakCap < total {
		t.Fatalf("peak capacity = %d, want >= %d", peakCap, total)
	}

	// Keep the last item dormant (at the tail of the slice) and remove all others from the
	// front/middle so tail pops cannot reclaim capacity on their own.
	dormant := items[total-1]
	for i := range total - 1 {
		l.RemoveWith(nil, items[i].idx, keep)
	}

	active, length, capacity := l.Storage()
	if active != 1 {
		t.Errorf("Storage() with 1 dormant item = (active=%d, len=%d, cap=%d), want active=1", active, length, capacity)
	}
	if capacity > 64 {
		t.Errorf("backing capacity with 1 dormant item = %d, want <= 64 (peak was %d)", capacity, peakCap)
	}

	// The dormant item's handle must remain valid after compaction/shrinking.
	l.RemoveWith(nil, dormant.idx, keep)
	if active, length, capacity := l.Storage(); active != 0 || length != 0 || capacity != 0 {
		t.Errorf("Storage() after removing dormant item = (%d, %d, %d), want (0, 0, 0)", active, length, capacity)
	}
	runtime.KeepAlive(items)
}

func TestWeakListConcurrentGCNoRevival(t *testing.T) {
	var l cache.WeakList[weakTestItem]
	var weakRefs []weak.Pointer[weakTestItem]

	func() {
		for i := range 32 {
			it := &weakTestItem{
				id: i,
			}
			weakRefs = append(weakRefs, weak.Make(it))
			l.Add(nil, it)
		}
	}()

	// Drive natural concurrent GC cycles via allocation churn while repeatedly probing HasLive,
	// without calling runtime.GC(). The epoch gate must prevent concurrent-mark revival.
	var sink []byte
	reclaimed := false
	for range 2000 {
		sink = make([]byte, 64<<10)
		if !l.HasLive(nil, nil) {
			reclaimed = true
			break
		}
	}
	runtime.KeepAlive(sink)

	if !reclaimed {
		t.Error("WeakList.HasLive stayed true under natural concurrent GC churn")
	}
	for i, wp := range weakRefs {
		if wp.Value() != nil {
			t.Errorf("weakRef[%d] still live after WeakList reported no live entries", i)
		}
	}
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package cache_test

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/cache"
)

func TestWeakMRUPinEvictAndReclaim(t *testing.T) {
	// Exceed Go's 16-byte tiny allocator threshold so entries occupy distinct allocations.
	type item struct {
		id int
		_  [24]byte
	}
	c := cache.NewWeakMRU[item](2, 1)
	var e1, e2, e3 cache.WeakEntry[item]

	load := func(val int) func() *item {
		return func() *item {
			return &item{
				id: val,
			}
		}
	}

	// Load e1 (slot 0), then e2 (e2 -> slot 0, e1 -> slot 1).
	v1 := c.Get(&e1, load(1))
	if v1.id != 1 {
		t.Errorf("e1 = %d, want 1", v1.id)
	}
	v2 := c.Get(&e2, load(2))
	if v2.id != 2 {
		t.Errorf("e2 = %d, want 2", v2.id)
	}
	v1 = nil
	v2 = nil

	// Re-access e1 to promote it from slot 1 to slot 0.
	if got := c.Get(&e1, load(99)).id; got != 1 {
		t.Errorf("e1 hit = %d, want 1", got)
	}
	// Load e3: evicts e2 (slot 1), keeping e3 (slot 0) and e1 (slot 1).
	if got := c.Get(&e3, load(3)).id; got != 3 {
		t.Errorf("e3 = %d, want 3", got)
	}

	runtime.GC()
	runtime.GC()
	if c.Peek(&e1) == nil {
		t.Error("promoted e1 was evicted")
	}
	if c.Peek(&e3) == nil {
		t.Error("most recently used e3 was not pinned")
	}
	if c.Peek(&e2) != nil {
		t.Error("evicted e2 was not reclaimed by GC")
	}

	c.Clear()
	runtime.GC()
	runtime.GC()
	if c.Peek(&e1) != nil || c.Peek(&e3) != nil {
		t.Error("entries still cached after Clear and GC")
	}
}

func TestWeakMRUConcurrent(t *testing.T) {
	c := cache.NewWeakMRU[int](4, 2)
	entries := make([]cache.WeakEntry[int], 8)
	var loads atomic.Int64

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 64 {
				idx := (id + i) % len(entries)
				got := *c.Get(&entries[idx], func() *int {
					loads.Add(1)
					v := new(int)
					*v = idx
					return v
				})
				if got != idx {
					t.Errorf("Get(%d) = %d, want %d", idx, got, idx)
				}
			}
		}(g)
	}
	wg.Wait()
	if loads.Load() == 0 {
		t.Error("expected at least one load")
	}
}

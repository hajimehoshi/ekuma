// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package cache_test

import (
	"runtime"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/cache"
)

func FuzzWeakList(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7})
	f.Add([]byte{0, 0, 0, 0, 2, 3, 4, 1, 5, 0, 6})

	f.Fuzz(func(t *testing.T, ops []byte) {
		if len(ops) > 128 {
			ops = ops[:128]
		}
		var l cache.WeakList[weakTestItem]
		var live []*weakTestItem
		var dropped []weak.Pointer[weakTestItem]
		nextID := 1

		keepIdx := func(it *weakTestItem, idx int) bool {
			it.idx = idx
			return true
		}

		for _, b := range ops {
			switch b % 7 {
			case 0, 1: // Add live item
				it := &weakTestItem{
					id: nextID,
				}
				nextID++
				it.idx = l.AddWith(nil, it, keepIdx)
				live = append(live, it)
			case 2: // Remove a live item explicitly
				if len(live) > 0 {
					pos := int(b) % len(live)
					it := live[pos]
					l.Remove(it.idx)
					live[pos] = live[len(live)-1]
					live[len(live)-1] = nil
					live = live[:len(live)-1]
				}
			case 3: // Drop strong reference without Remove (rely on GC)
				if len(live) > 0 {
					pos := int(b) % len(live)
					it := live[pos]
					dropped = append(dropped, weak.Make(it))
					live[pos] = live[len(live)-1]
					live[len(live)-1] = nil
					live = live[:len(live)-1]
				}
			case 4: // Interleave GC
				runtime.GC()
			case 5: // ForEach / RetainIndexed
				seen := make(map[int]bool, len(live))
				l.RetainIndexed(nil, func(it *weakTestItem, idx int) bool {
					it.idx = idx
					seen[it.id] = true
					return true
				})
				for _, it := range live {
					if !seen[it.id] {
						t.Errorf("live item %d missing from RetainIndexed", it.id)
					}
				}
			case 6: // Retain half of live items
				var kept []*weakTestItem
				l.RetainIndexed(nil, func(it *weakTestItem, idx int) bool {
					if it.id%2 == 0 {
						it.idx = idx
						return true
					}
					return false
				})
				for _, it := range live {
					if it.id%2 == 0 {
						kept = append(kept, it)
					}
				}
				live = kept
			}
		}

		// Verify all live items are still reachable and no dropped items are retained by l.
		liveSeen := make(map[int]bool, len(live))
		l.ForEach(nil, func(it *weakTestItem) {
			liveSeen[it.id] = true
		})
		for _, it := range live {
			if !liveSeen[it.id] {
				t.Errorf("live item %d lost from WeakList", it.id)
			}
		}

		// Drop all remaining live items and verify GC + sweep reclaims everything and releases backing storage.
		for _, it := range live {
			dropped = append(dropped, weak.Make(it))
		}
		live = nil

		for range 4 {
			runtime.GC()
		}
		if l.HasLive(nil, keepIdx) {
			t.Error("WeakList still reports live entries after all references dropped and GC'd")
		}
		if active, length, capacity := l.Storage(); active != 0 || length != 0 || capacity != 0 {
			t.Errorf("WeakList storage not released after full GC: (%d, %d, %d)", active, length, capacity)
		}
		for i, wp := range dropped {
			if wp.Value() != nil {
				t.Errorf("dropped item %d still reachable after GC", i)
			}
		}
	})
}

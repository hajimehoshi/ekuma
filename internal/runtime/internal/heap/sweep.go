// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package heap

import (
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

const (
	sweptMinInserts           = 256
	minShrinkSweptTable       = 64
	sweptTableBoundedSweepMax = 256
)

// sweptTable maps keys to values without keeping alive for good the values that nothing else
// refers to. The zero value is an empty table.
//
// A value is found under its key for as long as anything else refers to it. A value that the
// table keeps (see [sweptTable.put]) is also found while the table keeps it, and a value stored
// strong at least until the next sweep. Once a value was collected, its key is not found, and
// the entry is removed when the table is swept.
type sweptTable[K comparable, V any] struct {
	entries map[K]sweptRef[V]

	// peak is the largest entry count observed in the current backing map.
	peak int

	// sweepAt is the number of entries from which an insertion sweeps the table. An insertion
	// into a table with fewer entries than the minimum that put is given does not sweep it.
	sweepAt int

	// inserts counts the insertions into a table of at least that minimum and fewer than sweepAt
	// entries. Once inserts reaches sweptMinInserts, the table is swept if a GC cycle
	// ended since epoch, the GC epoch at the last sweep.
	// partial reports whether the last sweep at epoch was a bounded partial sweep, so
	// [SpaceSweepStale] still needs to run a full sweep in that epoch.
	inserts uint16
	partial bool
	epoch   uint32
}

// sweptRef is the value of an entry of a [sweptTable]: strong for kept values and for values
// stored strong that no sweep has reached yet, weak otherwise.
type sweptRef[V any] struct {
	strong *V
	weak   weak.Pointer[V]
}

func (r sweptRef[V]) value() *V {
	if r.strong != nil {
		return r.strong
	}
	return r.weak.Value()
}

// get returns the value under key, or nil.
func (t *sweptTable[K, V]) get(key K) *V {
	r, ok := t.entries[key]
	if !ok {
		return nil
	}
	return r.value()
}

// put sets the value under key to v, which must not be nil. It does not sweep a table that has
// fewer than minSweep entries. When storeWeak is true, entries for which keep reports false are
// stored weak immediately; otherwise they are stored strong until the next sweep. The values for
// which keep reports true are kept alive by the table; keep may be nil.
func (t *sweptTable[K, V]) put(p poll.Poller, key K, v *V, minSweep int, storeWeak bool, keep func(*V) bool) {
	sweptTablePut(t, poll.Active{Poller: p}, key, v, minSweep, storeWeak, keep)
}

func sweptTablePut[K comparable, V any, P poll.Mode](t *sweptTable[K, V], p P, key K, v *V, minSweep int, storeWeak bool, keep func(*V) bool) {
	if len(t.entries) > 0 {
		if len(t.entries) >= max(t.sweepAt, minSweep) {
			if !storeWeak {
				sweptTableSweep(t, p, keep)
			} else if _, ok := gcCyclesElapsed(t.epoch); ok || t.partial {
				sweptTableSweep(t, p, keep)
			} else {
				t.sweepAt = max(minSweep, len(t.entries)+len(t.entries)/2)
			}
		} else if len(t.entries) >= minSweep {
			t.inserts++
			if t.inserts >= sweptMinInserts {
				t.inserts = 0
				if _, ok := gcCyclesElapsed(t.epoch); ok || t.partial {
					sweptTableSweep(t, p, keep)
				}
			}
		}
	}
	sweptTableStore(t, p, key, v, !storeWeak || (keep != nil && keep(v)))
}

func sweptTableStore[K comparable, V any, P poll.Mode](t *sweptTable[K, V], p P, key K, v *V, strong bool) {
	if poll.Enabled[P]() {
		poll.BeforeAllocFor[struct {
			key   K
			value sweptRef[V]
		}](p, 1)
	}
	if t.entries == nil {
		// The first sweep establishes the epoch at the table's watermark.
		t.entries = map[K]sweptRef[V]{}
	}
	if strong {
		t.entries[key] = sweptRef[V]{strong: v}
	} else {
		t.entries[key] = sweptRef[V]{weak: weak.Make(v)}
	}
	t.peak = max(t.peak, len(t.entries))
}

// keep promotes the entry under key to a strong reference to v.
func (t *sweptTable[K, V]) keep(key K, v *V) {
	if t.entries != nil {
		t.entries[key] = sweptRef[V]{
			strong: v,
		}
		t.peak = max(t.peak, len(t.entries))
	}
}

// sweep removes the entries whose values were collected, and stops keeping alive the values for
// which keep no longer reports true.
func (t *sweptTable[K, V]) sweep(p poll.Poller, keep func(*V) bool) {
	sweptTableSweep(t, poll.Active{Poller: p}, keep)
}

func sweptTableSweep[K comparable, V any, P poll.Mode](t *sweptTable[K, V], p P, keep func(*V) bool) {
	t.peak = max(t.peak, len(t.entries))
	var pacer poll.Pacer
	for k, r := range t.entries {
		poll.Step(&pacer, p)
		if r.strong != nil {
			if keep != nil && keep(r.strong) {
				continue
			}
			t.entries[k] = sweptRef[V]{weak: weak.Make(r.strong)}
			continue
		}
		if r.weak.Value() == nil {
			delete(t.entries, k)
		}
	}
	poll.Flush(&pacer, p)
	// A map keeps the memory of its largest size, so a table that dropped well below its
	// peak is copied to a new map, and an empty table releases its map entirely.
	if poll.ShouldShrinkMap(len(t.entries), t.peak, minShrinkSweptTable) {
		t.entries = poll.ShrinkMapMode(p, t.entries, t.peak, minShrinkSweptTable)
		t.peak = len(t.entries)
	}
	n := len(t.entries)
	t.sweepAt = n + n/2
	t.inserts = 0
	t.partial = false
	t.epoch = currentGCEpoch()
}

// sweptTablePutWeakBounded inserts a weak entry into t with at most [sweptTableBoundedSweepMax]
// entries scanned inline so unpolled callers stay O(1). Full sweeps and shrinking of larger
// tables run in [SpaceSweepStale].
func sweptTablePutWeakBounded[K comparable, V any, P poll.Mode](t *sweptTable[K, V], p P, key K, v *V, minSweep int) {
	if len(t.entries) > 0 {
		if len(t.entries) >= max(t.sweepAt, minSweep) {
			if ep, ok := gcCyclesElapsed(t.epoch); ok {
				sweptTableSweepWeakBounded(t, ep)
			} else {
				t.sweepAt = max(minSweep, len(t.entries)+len(t.entries)/2)
			}
		} else if len(t.entries) >= minSweep {
			t.inserts++
			if t.inserts >= sweptMinInserts {
				t.inserts = 0
				if ep, ok := gcCyclesElapsed(t.epoch); ok {
					sweptTableSweepWeakBounded(t, ep)
				}
			}
		}
	}
	sweptTableStore(t, p, key, v, false)
}

func sweptTableSweepWeakBounded[K comparable, V any](t *sweptTable[K, V], ep uint32) {
	if len(t.entries) <= sweptTableBoundedSweepMax {
		sweptTableSweep(t, poll.Noop{}, nil)
		return
	}
	t.peak = max(t.peak, len(t.entries))
	var scanned int
	//ekuma:bounded-chunk scans at most sweptTableBoundedSweepMax (256) entries per unpolled step
	for k, r := range t.entries {
		if r.strong != nil {
			t.entries[k] = sweptRef[V]{weak: weak.Make(r.strong)}
		} else if r.weak.Value() == nil {
			delete(t.entries, k)
		}
		if scanned++; scanned >= sweptTableBoundedSweepMax {
			break
		}
	}
	if len(t.entries) == 0 {
		t.entries = nil
		t.peak = 0
	}
	t.sweepAt = len(t.entries) + sweptTableBoundedSweepMax/2
	t.inserts = 0
	t.partial = len(t.entries) > 0
	t.epoch = ep
}

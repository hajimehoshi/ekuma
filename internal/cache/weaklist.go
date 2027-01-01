// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package cache

import (
	"runtime/metrics"
	"sync"
	"sync/atomic"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

// weakListMinShrink is the capacity below which a WeakList keeps its backing slice.
const weakListMinShrink = 64

var (
	gcSampleMu    sync.Mutex
	cachedGCEpoch atomic.Uint32
	gcSample      = [1]metrics.Sample{
		{
			Name: "/gc/cycles/total:gc-cycles",
		},
	}
)

// currentGCEpoch returns the number of completed GC cycles plus one.
func currentGCEpoch() uint32 {
	if gcSampleMu.TryLock() {
		defer gcSampleMu.Unlock()
		metrics.Read(gcSample[:])
		ep := uint32(gcSample[0].Value.Uint64()) + 1
		cachedGCEpoch.Store(ep)
		return ep
	}
	if ep := cachedGCEpoch.Load(); ep != 0 {
		return ep
	}
	return currentGCEpochLocked()
}

func currentGCEpochLocked() uint32 {
	gcSampleMu.Lock()
	defer gcSampleMu.Unlock()
	metrics.Read(gcSample[:])
	ep := uint32(gcSample[0].Value.Uint64()) + 1
	cachedGCEpoch.Store(ep)
	return ep
}

type weakListSlot[T any] struct {
	ptr  weak.Pointer[T]
	next int32
}

// WeakList tracks weak references to values of type T with slot reuse,
// GC-epoch-gated amortized sweeping, and automatic backing-slice shrinking.
// The zero value is empty and ready to use.
type WeakList[T any] struct {
	slots          []weakListSlot[T]
	active         int
	addsSinceSweep int
	free           int32
	sweepEpoch     uint32
}

// Active returns the number of non-empty slots currently tracked by l.
// This is an upper bound on the number of live values until the next sweep.
func (l *WeakList[T]) Active() int {
	return l.active
}

// Storage returns the active slot count, backing slice length, and backing slice capacity.
func (l *WeakList[T]) Storage() (active, length, capacity int) {
	return l.active, len(l.slots), cap(l.slots)
}

// Clear drops all entries and releases the backing slice.
func (l *WeakList[T]) Clear() {
	l.slots = nil
	l.active = 0
	l.addsSinceSweep = 0
	l.free = 0
}

// Add registers v in l and returns its slot index.
func (l *WeakList[T]) Add(p poll.Poller, v *T) int {
	return l.AddWith(p, v, nil)
}

// AddWith registers v in l and returns its slot index.
// When an amortized sweep runs during insertion, keep is called with each live value and
// its compacted slot index; returning false drops the entry. If keep is nil, all live values
// are retained.
func (l *WeakList[T]) AddWith(p poll.Poller, v *T, keep func(*T, int) bool) int {
	if len(l.slots) == 0 && l.sweepEpoch == 0 {
		l.sweepEpoch = currentGCEpoch() - 1
	}
	l.addsSinceSweep++
	if cap(l.slots) > weakListMinShrink &&
		(l.active <= cap(l.slots)/4 || l.addsSinceSweep >= max(weakListMinShrink, len(l.slots)/4)) {
		if ep := currentGCEpoch(); int32(ep-l.sweepEpoch) >= 2 {
			l.sweep(p, ep, keep)
		}
	}
	if l.free != 0 {
		idx := int(l.free - 1)
		l.free = l.slots[idx].next
		l.slots[idx] = weakListSlot[T]{
			ptr: weak.Make(v),
		}
		l.active++
		return idx
	}
	if len(l.slots) == cap(l.slots) {
		if cap(l.slots) > 0 {
			if ep := currentGCEpoch(); int32(ep-l.sweepEpoch) >= 2 {
				l.sweep(p, ep, keep)
			}
		}
		if len(l.slots) > cap(l.slots)/2 || len(l.slots) == cap(l.slots) {
			nextCap := max(4, cap(l.slots)*2)
			next := poll.MakeSliceCap[weakListSlot[T]](p, len(l.slots), nextCap)
			poll.Copy(p, next, l.slots)
			l.slots = next
		}
	}
	idx := len(l.slots)
	l.slots = append(l.slots, weakListSlot[T]{
		ptr: weak.Make(v),
	})
	l.active++
	return idx
}

// Remove detaches the slot at idx without dereferencing its weak pointer.
func (l *WeakList[T]) Remove(idx int) {
	if idx < 0 || idx >= len(l.slots) {
		return
	}
	if l.slots[idx].ptr == (weak.Pointer[T]{}) {
		return
	}
	l.active--
	if l.active == 0 {
		l.Clear()
		return
	}
	if idx == len(l.slots)-1 {
		l.slots[idx] = weakListSlot[T]{}
		l.slots = l.slots[:idx]
		return
	}
	l.slots[idx] = weakListSlot[T]{
		next: l.free,
	}
	l.free = int32(idx + 1)
}

// ShouldShrinkOnRemove reports whether the next removal from l will compact and shrink
// the backing slice.
func (l *WeakList[T]) ShouldShrinkOnRemove() bool {
	return l.active > 1 && cap(l.slots) > weakListMinShrink && l.active-1 <= cap(l.slots)/4
}

// RemoveWith detaches the slot at idx and compacts the backing slice when sparse.
// When compaction runs, keep is called with each live value and its new slot index;
// returning false drops the entry. If keep is nil, all live values are retained.
func (l *WeakList[T]) RemoveWith(p poll.Poller, idx int, keep func(*T, int) bool) {
	if idx < 0 || idx >= len(l.slots) {
		return
	}
	if l.slots[idx].ptr == (weak.Pointer[T]{}) {
		return
	}
	l.active--
	if l.active == 0 {
		l.Clear()
		return
	}
	if idx == len(l.slots)-1 {
		l.slots[idx] = weakListSlot[T]{}
		l.slots = l.slots[:idx]
	} else {
		l.slots[idx] = weakListSlot[T]{
			next: l.free,
		}
		l.free = int32(idx + 1)
	}
	if cap(l.slots) > weakListMinShrink && l.active <= cap(l.slots)/4 {
		l.sweep(p, currentGCEpoch(), keep)
	}
}

// HasLive reports whether l contains any live entries, sweeping when at least two GC cycles
// have elapsed since the last sweep or when the backing slice is sparse.
func (l *WeakList[T]) HasLive(p poll.Poller, keep func(*T, int) bool) bool {
	if l.active == 0 {
		return false
	}
	ep := currentGCEpoch()
	if int32(ep-l.sweepEpoch) >= 2 || (cap(l.slots) > weakListMinShrink && l.active <= cap(l.slots)/4) {
		l.sweep(p, ep, keep)
	}
	return l.active > 0
}

// ForEach calls fn for every live value in l, compacting out expired entries and shrinking
// the backing slice when sparse.
func (l *WeakList[T]) ForEach(p poll.Poller, fn func(*T)) {
	l.sweep(p, currentGCEpoch(), func(v *T, _ int) bool {
		fn(v)
		return true
	})
}

// Retain calls keep for every live value in l, dropping expired entries and entries for
// which keep returns false, then shrinking the backing slice when sparse.
func (l *WeakList[T]) Retain(p poll.Poller, keep func(*T) bool) {
	l.sweep(p, currentGCEpoch(), func(v *T, _ int) bool {
		return keep(v)
	})
}

// RetainIndexed calls keep for every live value in l with its compacted slot index,
// dropping expired entries and entries for which keep returns false.
func (l *WeakList[T]) RetainIndexed(p poll.Poller, keep func(*T, int) bool) {
	l.sweep(p, currentGCEpoch(), keep)
}

func (l *WeakList[T]) sweep(p poll.Poller, epoch uint32, keep func(*T, int) bool) {
	n := 0
	var pacer poll.Pacer
	for _, s := range l.slots {
		pacer.Step(p)
		if s.ptr == (weak.Pointer[T]{}) {
			continue
		}
		if v := s.ptr.Value(); v != nil && (keep == nil || keep(v, n)) {
			l.slots[n] = weakListSlot[T]{
				ptr: s.ptr,
			}
			n++
		}
	}
	pacer.Flush(p)
	if n < len(l.slots) {
		poll.Clear(p, l.slots[n:])
		l.slots = l.slots[:n]
	}
	l.active = n
	l.addsSinceSweep = 0
	l.free = 0
	l.sweepEpoch = epoch
	l.slots = poll.ShrinkSlice(p, l.slots, weakListMinShrink)
}

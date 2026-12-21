// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package waiterlist provides lists of waiters that refer to the waiters weakly.
package waiterlist

import (
	"sync/atomic"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

// Waiter is a waiter with the data of its user, which is in at most one list.
type Waiter[T any] struct {
	// Data is the data of the user.
	Data T

	// index is the index of the waiter list that the waiter is in or was last in.
	index int

	// listed reports whether the waiter is in its waiter list, and pos is its position there.
	listed   bool
	pos      int
	sequence uint64
}

// Lists holds waiter lists by index, which do not keep their waiters from being collected, and must
// not be used concurrently except for MarkNeedsSweep.
type Lists[T any] struct {
	// lists holds only the lists in which waiters are listed, collected ones included.
	lists poll.PeakMap[int, *list[T]]

	// addsSinceSweep is the number of Add calls since the last full Sweep.
	addsSinceSweep int

	// lastSweptTotal is the number of live waiters remaining after the last full Sweep.
	lastSweptTotal int
	needsSweep     atomic.Bool
	sequence       uint64
}

// MarkNeedsSweep requests a sweep at the next list operation.
func (s *Lists[T]) MarkNeedsSweep() { s.needsSweep.Store(true) }

func (s *Lists[T]) sweepIfNeeded() {
	if s.needsSweep.Load() {
		s.Sweep()
	}
}

// Add adds w, which must not be in any list, at the end of the list of index.
func (s *Lists[T]) Add(index int, w *Waiter[T]) {
	if s.needsSweep.Load() || s.addsSinceSweep >= 2*max(s.lastSweptTotal, minFullSweep) {
		s.Sweep()
	}
	l := s.lists.At(index)
	if l == nil {
		l = &list[T]{}
		s.lists.Set(index, l)
	}
	if len(l.entries) >= 2*max(l.swept, minSweep) {
		l.sweep()
	}
	s.sequence++
	w.sequence = s.sequence
	w.index = index
	w.listed = true
	w.pos = l.base + len(l.entries)
	oldCap := cap(l.entries)
	l.entries = append(l.entries, weak.Make(w))
	if cap(l.entries) != oldCap {
		l.head = 0
	}
	l.listed++
	s.addsSinceSweep++
}

// Remove removes w, which must not be in the lists of another Lists, from its list and reports
// whether it was in one.
func (s *Lists[T]) Remove(w *Waiter[T]) bool {
	s.sweepIfNeeded()
	if !w.listed {
		return false
	}
	l := s.lists.At(w.index)
	l.remove(w)
	s.compactList(w.index, l)
	return true
}

// RemoveFirst removes and returns the first count waiters of the list of index. count must not be
// negative and may be +Inf.
func (s *Lists[T]) RemoveFirst(index int, count float64) []*Waiter[T] {
	return s.RemoveThrough(index, count, s.sequence)
}

// Sequence returns the sequence number of the most recent addition.
func (s *Lists[T]) Sequence() uint64 { return s.sequence }

// RemoveThrough is like RemoveFirst but excludes waiters added after sequence.
func (s *Lists[T]) RemoveThrough(index int, count float64, sequence uint64) []*Waiter[T] {
	s.sweepIfNeeded()
	if s.lists.At(index) == nil {
		return nil
	}
	return s.removeFirst(index, count, sequence)
}

// removeFirst implements RemoveFirst for an index that has a list. The collected waiters do not
// count.
func (s *Lists[T]) removeFirst(index int, count float64, sequence uint64) []*Waiter[T] {
	l := s.lists.At(index)
	var ws []*Waiter[T]
	n := 0
	//ekuma:bounded-loop waiter list maintenance under Atomics mutex lock; cannot panic with InterruptSignal
	for ; n < len(l.entries) && float64(len(ws)) < count; n++ {
		e := l.entries[n]
		if e == (weak.Pointer[Waiter[T]]{}) {
			continue
		}
		w := e.Value()
		if w != nil && w.sequence > sequence {
			break
		}
		l.listed--
		if w != nil {
			w.listed = false
			ws = append(ws, w)
		}
	}
	//ekuma:bounded-bulk clears removed waiter slots under mutex lock during Atomics.notify
	clear(l.entries[:n])
	l.entries = l.entries[n:]
	l.base += n
	l.head += n
	s.compactList(index, l)
	return ws
}

func (s *Lists[T]) compactList(index int, l *list[T]) {
	if l.listed == 0 {
		s.lists.Delete(index)
		s.compact()
		return
	}
	if backingCap := l.head + cap(l.entries); backingCap >= minCompactPeak && l.listed*4 < backingCap {
		l.sweep()
		if l.listed == 0 {
			s.lists.Delete(index)
			s.compact()
		}
	}
}

// Len returns the number of indices currently holding waiter lists.
func (s *Lists[T]) Len() int {
	return s.lists.Len()
}

// Sweep removes collected waiters from all lists and reclaims empty lists.
func (s *Lists[T]) Sweep() {
	s.needsSweep.Store(false)
	total := 0
	//ekuma:bounded-loop waiter list maintenance under Atomics mutex lock; cannot panic with InterruptSignal
	for index, l := range s.lists.All() {
		l.sweep()
		if l.listed == 0 {
			s.lists.Delete(index)
		} else {
			total += l.listed
		}
	}
	s.lastSweptTotal = total
	s.addsSinceSweep = 0
	s.compact()
}

func (s *Lists[T]) compact() {
	s.lists.ShrinkIfNeeded(poll.Noop{}, minCompactPeak)
}

const (
	// minSweep is half the smallest length of a waiter list at which adding to it sweeps it.
	minSweep = 16

	// minFullSweep is half the smallest number of additions at which Add triggers a full Sweep.
	minFullSweep = 32

	// minCompactPeak is the smallest peak map length at which compact reallocates a sparse map.
	minCompactPeak = 64
)

// list is a waiter list, in the order in which the waiters were added. A removed or
// collected waiter leaves an empty entry until a sweep, which runs when the list has doubled
// since the last one.
type list[T any] struct {
	// entries holds the waiters from the position base on.
	entries []weak.Pointer[Waiter[T]]
	base    int

	// head is the number of elements sliced off the front of the current backing array.
	head int

	// listed is the number of the waiters in entries that are listed, collected ones included.
	listed int

	// swept is the length of entries after the last sweep.
	swept int
}

// remove removes the listed waiter w from l.
func (l *list[T]) remove(w *Waiter[T]) {
	w.listed = false
	l.entries[w.pos-l.base] = weak.Pointer[Waiter[T]]{}
	l.listed--
}

// sweep removes the empty entries and those of the collected waiters from l.
func (l *list[T]) sweep() {
	n := 0
	//ekuma:bounded-loop waiter list maintenance under Atomics mutex lock; cannot panic with InterruptSignal
	for _, e := range l.entries {
		if e == (weak.Pointer[Waiter[T]]{}) {
			continue
		}
		w := e.Value()
		if w == nil {
			l.listed--
			continue
		}
		w.pos = l.base + n
		l.entries[n] = e
		n++
	}
	if backingCap := l.head + cap(l.entries); backingCap >= minCompactPeak && n*4 <= backingCap {
		//ekuma:bounded-alloc runs under shared data block mutex without a poller
		compacted := make([]weak.Pointer[Waiter[T]], n)
		//ekuma:bounded-bulk compacts live waiters under mutex lock during waiterlist sweep
		copy(compacted, l.entries[:n])
		l.entries = compacted
		l.head = 0
	} else {
		//ekuma:bounded-bulk compacts live waiters under mutex lock during waiterlist sweep
		clear(l.entries[n:])
		l.entries = l.entries[:n]
	}
	l.swept = n
}

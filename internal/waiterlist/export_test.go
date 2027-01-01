// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package waiterlist

// HasMap reports whether the internal index map is non-nil.
func (s *Lists[T]) HasMap() bool {
	return s.lists.allocated()
}

// Peak returns the peak map length tracked for compaction.
func (s *Lists[T]) Peak() int {
	return s.lists.peak
}

// IsCompacting reports whether the internal index map is currently migrating from old to cur.
func (s *Lists[T]) IsCompacting() bool {
	return s.lists.old != nil
}

// SweepState reports whether a sweep pass is in progress along with lastSweptTotal and lastSweepEpoch.
func (s *Lists[T]) SweepState() (active bool, lastSweptTotal int, lastSweepEpoch uint32) {
	return s.sweepCur != nil, s.lastSweptTotal, s.lastSweepEpoch
}

// ListBackingCap returns the number of nodes retained by the list at index, or 0 if absent.
func (s *Lists[T]) ListBackingCap(index int) int {
	l := s.lists.at(index)
	if l == nil {
		return 0
	}
	return l.count
}

// ListEntriesLen returns the number of nodes retained by the list at index, or 0 if absent.
func (s *Lists[T]) ListEntriesLen(index int) int {
	l := s.lists.at(index)
	if l == nil {
		return 0
	}
	return l.count
}

// GCCyclesElapsedAt reports whether at least two GC cycles elapsed between lastEpoch and curEpoch.
func GCCyclesElapsedAt(lastEpoch, curEpoch uint32) bool {
	return gcCyclesElapsedAt(lastEpoch, curEpoch)
}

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

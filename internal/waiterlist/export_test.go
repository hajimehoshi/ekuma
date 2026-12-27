// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package waiterlist

// HasMap reports whether the internal index map is non-nil.
func (s *Lists[T]) HasMap() bool {
	return s.lists.Allocated()
}

// Peak returns the peak map length tracked for compaction.
func (s *Lists[T]) Peak() int {
	return s.lists.Peak()
}

// ListBackingCap returns the total backing capacity pinned by the list at index, or 0 if absent.
func (s *Lists[T]) ListBackingCap(index int) int {
	l := s.lists.At(index)
	if l == nil {
		return 0
	}
	return l.head + cap(l.entries)
}

// ListEntriesLen returns the active slice length of the list at index, or 0 if absent.
func (s *Lists[T]) ListEntriesLen(index int) int {
	l := s.lists.At(index)
	if l == nil {
		return 0
	}
	return len(l.entries)
}

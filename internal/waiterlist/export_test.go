// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package waiterlist

// HasMap reports whether the internal index map is non-nil.
func (s *Lists[T]) HasMap() bool {
	return s.lists != nil
}

// Peak returns the peak map length tracked for compaction.
func (s *Lists[T]) Peak() int {
	return s.peak
}

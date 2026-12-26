// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package poll

import "iter"

// DefaultMinShrinkPeak is the default peak entry count below which [PeakMap]
// does not reallocate to shrink.
const DefaultMinShrinkPeak = 64

// PeakMap wraps a map with peak-size tracking so sparse maps can be reallocated
// to release memory. The zero value is ready to use.
type PeakMap[K comparable, V any] struct {
	m    map[K]V
	peak int
}

// Get returns the value associated with k and reports whether k is present.
func (m *PeakMap[K, V]) Get(k K) (V, bool) {
	v, ok := m.m[k]
	return v, ok
}

// At returns the value associated with k, or the zero value of V if k is absent.
func (m *PeakMap[K, V]) At(k K) V {
	return m.m[k]
}

// Has reports whether k is present in m.
func (m *PeakMap[K, V]) Has(k K) bool {
	_, ok := m.m[k]
	return ok
}

// BeforeSet charges p for inserting an entry into m.
func (m *PeakMap[K, V]) BeforeSet(p Poller) {
	BeforeAllocFor[struct {
		key   K
		value V
	}](p, 1)
}

// Set associates v with k in m.
func (m *PeakMap[K, V]) Set(k K, v V) {
	if m.m == nil {
		m.m = make(map[K]V)
	}
	m.m[k] = v
	if len(m.m) > m.peak {
		m.peak = len(m.m)
	}
}

// Delete removes k from m.
func (m *PeakMap[K, V]) Delete(k K) {
	delete(m.m, k)
}

// Len returns the number of entries in m.
func (m *PeakMap[K, V]) Len() int {
	return len(m.m)
}

// Peak returns the highest entry count observed since the last allocation or shrink.
func (m *PeakMap[K, V]) Peak() int {
	return m.peak
}

// Allocated reports whether m holds a non-nil backing map.
func (m *PeakMap[K, V]) Allocated() bool {
	return m.m != nil
}

// Reset discards all entries and releases the backing map.
func (m *PeakMap[K, V]) Reset() {
	m.m = nil
	m.peak = 0
}

func effectiveMinShrinkPeak(minCap int) int {
	if minCap <= 0 {
		return DefaultMinShrinkPeak
	}
	return minCap
}

// ShrinkIfNeeded releases an empty map or reallocates m when its length is at most
// a quarter of its peak above minCap, polling p before large allocations and while copying.
// A non-positive minCap uses [DefaultMinShrinkPeak]. It reports whether m was released or rebuilt.
func (m *PeakMap[K, V]) ShrinkIfNeeded(p Poller, minCap int) bool {
	n := len(m.m)
	if n == 0 {
		if m.m == nil && m.peak == 0 {
			return false
		}
		m.m = nil
		m.peak = 0
		return true
	}
	floor := effectiveMinShrinkPeak(minCap)
	if !ShouldShrinkMap(n, m.peak, floor) {
		return false
	}
	m.m = ShrinkMap(p, m.m, m.peak, floor)
	m.peak = n
	return true
}

// All returns an iterator over all entries in m.
func (m *PeakMap[K, V]) All() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for k, v := range m.m {
			if !yield(k, v) {
				return
			}
		}
	}
}

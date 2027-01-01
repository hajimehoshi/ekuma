// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2027 Hajime Hoshi

package poll

import (
	"bytes"
	"hash/maphash"
	"iter"
)

var stringMapHashSeed = maphash.MakeSeed()

// maxDirectStringKeyBytes is the maximum byte length of a string-like key stored
// directly in a Go map. Longer keys use a chunked content hash so lookups, inserts,
// and Go map rehashes stay bounded.
const maxDirectStringKeyBytes = 1024

// maxClearStringMapEntries is the largest map size cleared in place by Clear;
// larger maps are dropped to avoid unbounded clear work and excess retention.
const maxClearStringMapEntries = 256

// EqualBytes reports whether a and b have identical bytes, polling poller along a long
// common prefix. A nil poller skips polling.
func EqualBytes(poller Poller, a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	if poller == nil || len(a) < WorkThreshold {
		return bytes.Equal(a, b)
	}
	return equalBytesSlow(poller, a, b)
}

//go:noinline
func equalBytesSlow(poller Poller, a, b []byte) bool {
	if poller == Bounded {
		checkBoundedStringCompare(len(a))
		return bytes.Equal(a, b)
	}
	if len(a) <= Interval {
		chargeWork(poller, len(a))
		return bytes.Equal(a, b)
	}
	polled := false
	for len(a) > Interval {
		if !bytes.Equal(a[:Interval], b[:Interval]) {
			if !polled {
				chargeWork(poller, Interval)
			}
			return false
		}
		a, b = a[Interval:], b[Interval:]
		poller.Poll()
		polled = true
	}
	return bytes.Equal(a, b)
}

// HashString hashes s in bounded chunks, polling poller via pacer.
func HashString[K ~string](poller Poller, pacer *Pacer, s K) uint64 {
	if len(s) <= Interval {
		if poller != nil {
			pacer.Steps(poller, max(1, len(s)))
		}
		return maphash.String(stringMapHashSeed, string(s))
	}
	var h maphash.Hash
	h.SetSeed(stringMapHashSeed)
	for len(s) > Interval {
		h.WriteString(string(s[:Interval]))
		s = s[Interval:]
		if poller != nil {
			poller.Poll()
		}
	}
	if len(s) > 0 {
		h.WriteString(string(s))
		if poller != nil {
			pacer.Steps(poller, len(s))
		}
	}
	return h.Sum64()
}

// HashBytes hashes b in bounded chunks, polling poller via pacer.
func HashBytes(poller Poller, pacer *Pacer, b []byte) uint64 {
	if len(b) <= Interval {
		if poller != nil {
			pacer.Steps(poller, max(1, len(b)))
		}
		return maphash.Bytes(stringMapHashSeed, b)
	}
	var h maphash.Hash
	h.SetSeed(stringMapHashSeed)
	for len(b) > Interval {
		h.Write(b[:Interval])
		b = b[Interval:]
		if poller != nil {
			poller.Poll()
		}
	}
	if len(b) > 0 {
		h.Write(b)
		if poller != nil {
			pacer.Steps(poller, len(b))
		}
	}
	return h.Sum64()
}

type stringMapEntry[K ~string, V any] struct {
	key K
	val V
}

type stringMapBucketEntry[K ~string, V any] struct {
	hash   uint64
	bucket []stringMapEntry[K, V]
}

// StringMap maps string-like keys to V while bounding map hashing, key equality,
// and allocation charging to [Interval]. The zero value is ready to use.
type StringMap[K ~string, V any] struct {
	short     map[K]V
	large     map[uint64][]stringMapEntry[K, V]
	shortPeak int
	largePeak int
	n         int
}

// Len returns the number of entries in m.
func (m *StringMap[K, V]) Len() int {
	return m.n
}

// Allocated reports whether m holds a non-nil backing map.
func (m *StringMap[K, V]) Allocated() bool {
	return m.short != nil || m.large != nil
}

// Clear removes all entries from m, retaining small backing maps for reuse.
func (m *StringMap[K, V]) Clear() {
	if m.shortPeak > maxClearStringMapEntries || len(m.short) > maxClearStringMapEntries {
		m.short = nil
		m.shortPeak = 0
	} else {
		clear(m.short)
	}
	if m.largePeak > maxClearStringMapEntries || len(m.large) > maxClearStringMapEntries {
		m.large = nil
		m.largePeak = 0
	} else {
		clear(m.large)
	}
	m.n = 0
}

// Reset removes all entries and releases the backing maps.
func (m *StringMap[K, V]) Reset() {
	m.short = nil
	m.large = nil
	m.shortPeak = 0
	m.largePeak = 0
	m.n = 0
}

// All returns an iterator over all entries in m.
func (m *StringMap[K, V]) All() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for k, v := range m.short {
			if !yield(k, v) {
				return
			}
		}
		for _, bucket := range m.large {
			for _, e := range bucket {
				if !yield(e.key, e.val) {
					return
				}
			}
		}
	}
}

// InitShort pre-allocates the short-key map with room for hint entries when nil.
func (m *StringMap[K, V]) InitShort(poller Poller, hint int) {
	if m.short == nil {
		m.short = MakeMap[K, V](poller, hint)
		m.shortPeak = max(m.shortPeak, mapInitHint[K, V](hint))
	}
}

//go:noinline
func (m *StringMap[K, V]) allocShort(poller Poller) {
	m.short = MakeMap[K, V](poller, 1)
}

// Get returns the value associated with key and reports whether key is present.
func (m *StringMap[K, V]) Get(poller Poller, pacer *Pacer, key K) (V, bool) {
	if len(key) > maxDirectStringKeyBytes {
		return m.getLarge(poller, pacer, key)
	}
	if poller != nil {
		pacer.Steps(poller, max(1, len(key)))
	}
	v, ok := m.short[key]
	return v, ok
}

//go:noinline
func (m *StringMap[K, V]) getLarge(poller Poller, pacer *Pacer, key K) (V, bool) {
	if len(m.large) == 0 {
		var zero V
		return zero, false
	}
	h := HashString(poller, pacer, key)
	return m.getLargeHash(poller, pacer, h, key)
}

func (m *StringMap[K, V]) getLargeHash(poller Poller, pacer *Pacer, h uint64, key K) (V, bool) {
	for _, e := range m.large[h] {
		pacer.Step(poller)
		if EqualString(poller, e.key, key) {
			return e.val, true
		}
	}
	var zero V
	return zero, false
}

// Set associates val with key in m.
func (m *StringMap[K, V]) Set(poller Poller, pacer *Pacer, key K, val V) {
	if len(key) > maxDirectStringKeyBytes {
		m.setLarge(poller, pacer, key, val)
		return
	}
	if poller != nil {
		pacer.Steps(poller, max(1, len(key)))
	}
	if m.short == nil {
		m.allocShort(poller)
	}
	if _, exists := m.short[key]; !exists {
		if poller != nil {
			BeforeAllocFor[stringMapEntry[K, V]](poller, 1)
		}
		m.short[key] = val
		m.n++
		if len(m.short) > m.shortPeak {
			m.shortPeak = len(m.short)
		}
		return
	}
	m.short[key] = val
}

//go:noinline
func (m *StringMap[K, V]) setLarge(poller Poller, pacer *Pacer, key K, val V) {
	h := HashString(poller, pacer, key)
	m.setLargeHash(poller, pacer, h, key, val)
}

func (m *StringMap[K, V]) setLargeHash(poller Poller, pacer *Pacer, h uint64, key K, val V) {
	if m.large == nil {
		m.large = MakeMap[uint64, []stringMapEntry[K, V]](poller, 1)
	}
	bucket := m.large[h]
	for i := range bucket {
		pacer.Step(poller)
		if EqualString(poller, bucket[i].key, key) {
			bucket[i].val = val
			return
		}
	}
	if len(bucket) == 0 {
		BeforeAllocFor[stringMapBucketEntry[K, V]](poller, 1)
	}
	m.large[h] = Append(poller, bucket, stringMapEntry[K, V]{
		key: key,
		val: val,
	})
	m.n++
	if len(m.large) > m.largePeak {
		m.largePeak = len(m.large)
	}
}

// Delete removes key from m.
func (m *StringMap[K, V]) Delete(poller Poller, pacer *Pacer, key K) {
	if len(key) <= maxDirectStringKeyBytes {
		if poller != nil {
			pacer.Steps(poller, max(1, len(key)))
		}
		before := len(m.short)
		delete(m.short, key)
		if len(m.short) < before {
			m.n--
		}
		return
	}
	m.deleteLarge(poller, pacer, key)
}

//go:noinline
func (m *StringMap[K, V]) deleteLarge(poller Poller, pacer *Pacer, key K) {
	if len(m.large) == 0 {
		return
	}
	h := HashString(poller, pacer, key)
	m.deleteLargeHash(poller, pacer, h, key)
}

func (m *StringMap[K, V]) deleteLargeHash(poller Poller, pacer *Pacer, h uint64, key K) {
	bucket := m.large[h]
	for i := range bucket {
		pacer.Step(poller)
		if EqualString(poller, bucket[i].key, key) {
			last := len(bucket) - 1
			bucket[i] = bucket[last]
			bucket[last] = stringMapEntry[K, V]{}
			bucket = bucket[:last]
			if len(bucket) == 0 {
				delete(m.large, h)
			} else {
				m.large[h] = bucket
			}
			m.n--
			return
		}
	}
}

// StringSet tracks distinct string-like keys with polled hashing, equality,
// and allocation accounting. The zero value is ready to use.
type StringSet[K ~string] struct {
	m StringMap[K, struct{}]
}

// Len returns the number of keys in s.
func (s *StringSet[K]) Len() int {
	return s.m.Len()
}

// Allocated reports whether s holds a non-nil backing map.
func (s *StringSet[K]) Allocated() bool {
	return s.m.Allocated()
}

// Clear removes all keys from s, retaining small backing maps for reuse.
func (s *StringSet[K]) Clear() {
	s.m.Clear()
}

// Reset removes all keys and releases the backing maps.
func (s *StringSet[K]) Reset() {
	s.m.Reset()
}

// InitShort pre-allocates the short-key map with room for hint keys when nil.
func (s *StringSet[K]) InitShort(poller Poller, hint int) {
	s.m.InitShort(poller, hint)
}

// Has reports whether key is present in s.
func (s *StringSet[K]) Has(poller Poller, pacer *Pacer, key K) bool {
	_, ok := s.m.Get(poller, pacer, key)
	return ok
}

// Add inserts key into s and reports whether key was absent before the call.
func (s *StringSet[K]) Add(poller Poller, pacer *Pacer, key K) bool {
	before := s.m.n
	s.m.Set(poller, pacer, key, struct{}{})
	return s.m.n != before
}

// Delete removes key from s.
func (s *StringSet[K]) Delete(poller Poller, pacer *Pacer, key K) {
	s.m.Delete(poller, pacer, key)
}

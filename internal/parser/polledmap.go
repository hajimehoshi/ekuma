// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package parser

import (
	"hash/maphash"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

var parserHashSeed = maphash.MakeSeed()

// maxDirectKeyBytes is the maximum byte length of a string or wtf8.String key stored
// directly in a Go map. Longer keys use a chunked content hash so lookups and inserts poll.
const maxDirectKeyBytes = poll.Interval

func hashLargeString[K ~string](poller poll.Poller, pacer *poll.Pacer, s K) uint64 {
	var h maphash.Hash
	h.SetSeed(parserHashSeed)
	for len(s) > poll.Interval {
		h.WriteString(string(s[:poll.Interval]))
		s = s[poll.Interval:]
		if poller != nil {
			poller.Poll()
		}
	}
	if len(s) > 0 {
		h.WriteString(string(s))
		pacer.Steps(poller, len(s))
	}
	return h.Sum64()
}

type mapEntry[K any, V any] struct {
	key K
	val V
}

type hashBucketEntry[E any] struct {
	hash   uint64
	bucket []E
}

// polledStrMap maps string-like keys to V while bounding map hashing, key equality,
// and allocation charging to poll.Interval.
type polledStrMap[K ~string, V any] struct {
	short map[K]V
	large map[uint64][]mapEntry[K, V]
	n     int
}

func (m *polledStrMap[K, V]) len() int {
	return m.n
}

func (m *polledStrMap[K, V]) initShort(poller poll.Poller, hint int) {
	if m.short == nil {
		m.short = poll.MakeMap[K, V](poller, hint)
	}
}

//go:noinline
func (m *polledStrMap[K, V]) allocShort(poller poll.Poller) {
	m.short = poll.MakeMap[K, V](poller, 1)
}

func (m *polledStrMap[K, V]) get(poller poll.Poller, pacer *poll.Pacer, key K) (V, bool) {
	if len(key) > maxDirectKeyBytes {
		return m.getLarge(poller, pacer, key)
	}
	if poller != nil {
		pacer.Steps(poller, max(1, len(key)))
	}
	v, ok := m.short[key]
	return v, ok
}

//go:noinline
func (m *polledStrMap[K, V]) getLarge(poller poll.Poller, pacer *poll.Pacer, key K) (V, bool) {
	if len(m.large) == 0 {
		var zero V
		return zero, false
	}
	h := hashLargeString(poller, pacer, key)
	for _, e := range m.large[h] {
		pacer.Step(poller)
		if poll.EqualString(poller, e.key, key) {
			return e.val, true
		}
	}
	var zero V
	return zero, false
}

func (m *polledStrMap[K, V]) set(poller poll.Poller, pacer *poll.Pacer, key K, val V) {
	if len(key) > maxDirectKeyBytes {
		m.setLarge(poller, pacer, key, val)
		return
	}
	if m.short == nil {
		m.allocShort(poller)
	}
	before := len(m.short)
	m.short[key] = val
	if len(m.short) > before {
		m.n++
		if poller != nil {
			poll.BeforeAllocFor[mapEntry[K, V]](poller, 1)
		}
	}
	if poller != nil {
		pacer.Steps(poller, max(1, len(key)))
	}
}

//go:noinline
func (m *polledStrMap[K, V]) setLarge(poller poll.Poller, pacer *poll.Pacer, key K, val V) {
	h := hashLargeString(poller, pacer, key)
	if m.large == nil {
		m.large = poll.MakeMap[uint64, []mapEntry[K, V]](poller, 1)
	}
	bucket := m.large[h]
	for i := range bucket {
		pacer.Step(poller)
		if poll.EqualString(poller, bucket[i].key, key) {
			bucket[i].val = val
			return
		}
	}
	if len(bucket) == 0 {
		poll.BeforeAllocFor[hashBucketEntry[mapEntry[K, V]]](poller, 1)
	}
	m.large[h] = poll.Append(poller, bucket, mapEntry[K, V]{
		key: key,
		val: val,
	})
	m.n++
}

// polledStrSet tracks distinct string-like keys with polled hashing, equality, and allocation accounting.
type polledStrSet[K ~string] struct {
	m polledStrMap[K, struct{}]
}

func (s *polledStrSet[K]) len() int {
	return s.m.len()
}

func (s *polledStrSet[K]) initShort(poller poll.Poller, hint int) {
	s.m.initShort(poller, hint)
}

func (s *polledStrSet[K]) has(poller poll.Poller, pacer *poll.Pacer, key K) bool {
	_, ok := s.m.get(poller, pacer, key)
	return ok
}

func (s *polledStrSet[K]) add(poller poll.Poller, pacer *poll.Pacer, key K) bool {
	before := s.m.n
	s.m.set(poller, pacer, key, struct{}{})
	return s.m.n != before
}

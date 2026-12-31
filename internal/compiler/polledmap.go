// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler

import (
	"bytes"
	"hash/maphash"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

var compilerHashSeed = maphash.MakeSeed()

// maxDirectKeyBytes is the maximum byte length of a string or wtf8.String key stored
// directly in a Go map. Longer keys use a chunked content hash so lookups and inserts poll.
const maxDirectKeyBytes = poll.Interval

func equalBytes(poller poll.Poller, a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	if poller == nil || len(a) < poll.WorkThreshold {
		//ekuma:bounded-chunk length is below poll.WorkThreshold or unpolled
		return bytes.Equal(a, b)
	}
	if len(a) <= poll.Interval {
		poll.Work(poller, len(a))
		return bytes.Equal(a, b)
	}
	polled := false
	for len(a) > poll.Interval {
		if !bytes.Equal(a[:poll.Interval], b[:poll.Interval]) {
			if !polled {
				poll.Work(poller, poll.Interval)
			}
			return false
		}
		a, b = a[poll.Interval:], b[poll.Interval:]
		poller.Poll()
		polled = true
	}
	//ekuma:bounded-chunk remaining tail is at most poll.Interval bytes
	return bytes.Equal(a, b)
}

func hashLargeString[K ~string](poller poll.Poller, pacer *poll.Pacer, s K) uint64 {
	var h maphash.Hash
	h.SetSeed(compilerHashSeed)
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

func hashBytes(poller poll.Poller, pacer *poll.Pacer, b []byte) uint64 {
	if len(b) <= poll.Interval {
		pacer.Steps(poller, max(1, len(b)))
		//ekuma:bounded-chunk length is at most poll.Interval
		return maphash.Bytes(compilerHashSeed, b)
	}
	var h maphash.Hash
	h.SetSeed(compilerHashSeed)
	for len(b) > poll.Interval {
		h.Write(b[:poll.Interval])
		b = b[poll.Interval:]
		if poller != nil {
			poller.Poll()
		}
	}
	if len(b) > 0 {
		h.Write(b)
		pacer.Steps(poller, len(b))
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

func (m *polledStrMap[K, V]) clear() {
	//ekuma:bounded-bulk callers guard clear by keepMaps or small-map thresholds
	clear(m.short)
	//ekuma:bounded-bulk callers guard clear by keepMaps or small-map thresholds
	clear(m.large)
	m.n = 0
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

func (m *polledStrMap[K, V]) delete(poller poll.Poller, pacer *poll.Pacer, key K) {
	if len(key) <= maxDirectKeyBytes {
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
func (m *polledStrMap[K, V]) deleteLarge(poller poll.Poller, pacer *poll.Pacer, key K) {
	if len(m.large) == 0 {
		return
	}
	h := hashLargeString(poller, pacer, key)
	bucket := m.large[h]
	for i := range bucket {
		pacer.Step(poller)
		if poll.EqualString(poller, bucket[i].key, key) {
			last := len(bucket) - 1
			bucket[i] = bucket[last]
			bucket[last] = mapEntry[K, V]{}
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

// polledStrSet tracks distinct string-like keys with polled hashing, equality, and allocation accounting.
type polledStrSet[K ~string] struct {
	m polledStrMap[K, struct{}]
}

func (s *polledStrSet[K]) len() int {
	return s.m.len()
}

func (s *polledStrSet[K]) clear() {
	s.m.clear()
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

// polledBytesMap maps immutable byte slices to V without copying keys to strings,
// bounding hashing, comparison, and allocation charging to poll.Interval.
type polledBytesMap[V any] struct {
	m map[uint64][]mapEntry[[]byte, V]
	n int
}

func (m *polledBytesMap[V]) len() int {
	return m.n
}

func (m *polledBytesMap[V]) clear() {
	//ekuma:bounded-bulk callers guard clear by keepMaps or small-map thresholds
	clear(m.m)
	m.n = 0
}

func (m *polledBytesMap[V]) get(poller poll.Poller, pacer *poll.Pacer, key []byte) (V, bool) {
	if len(m.m) == 0 {
		var zero V
		return zero, false
	}
	h := hashBytes(poller, pacer, key)
	for _, e := range m.m[h] {
		pacer.Step(poller)
		if equalBytes(poller, e.key, key) {
			return e.val, true
		}
	}
	var zero V
	return zero, false
}

func (m *polledBytesMap[V]) set(poller poll.Poller, pacer *poll.Pacer, key []byte, val V) {
	h := hashBytes(poller, pacer, key)
	if m.m == nil {
		m.m = poll.MakeMap[uint64, []mapEntry[[]byte, V]](poller, 1)
	}
	bucket := m.m[h]
	for i := range bucket {
		pacer.Step(poller)
		if equalBytes(poller, bucket[i].key, key) {
			bucket[i].val = val
			return
		}
	}
	if len(bucket) == 0 {
		poll.BeforeAllocFor[hashBucketEntry[mapEntry[[]byte, V]]](poller, 1)
	}
	m.m[h] = poll.Append(poller, bucket, mapEntry[[]byte, V]{
		key: key,
		val: val,
	})
	m.n++
}

// polledScopeDeclMap maps scopeDeclKey to BindingID while keeping long binding names polled.
type polledScopeDeclMap struct {
	short map[scopeDeclKey]BindingID
	large map[uint64][]mapEntry[scopeDeclKey, BindingID]
	n     int
}

func (m *polledScopeDeclMap) len() int {
	return m.n
}

func (m *polledScopeDeclMap) clear() {
	//ekuma:bounded-bulk callers guard clear by keepMaps or small-map thresholds
	clear(m.short)
	//ekuma:bounded-bulk callers guard clear by keepMaps or small-map thresholds
	clear(m.large)
	m.n = 0
}

func (m *polledScopeDeclMap) get(poller poll.Poller, pacer *poll.Pacer, key scopeDeclKey) BindingID {
	if len(key.name) <= maxDirectKeyBytes {
		if poller != nil {
			pacer.Steps(poller, max(1, len(key.name)))
		}
		return m.short[key]
	}
	return m.getLarge(poller, pacer, key)
}

//go:noinline
func (m *polledScopeDeclMap) getLarge(poller poll.Poller, pacer *poll.Pacer, key scopeDeclKey) BindingID {
	if len(m.large) == 0 {
		return NoBinding
	}
	h := hashLargeString(poller, pacer, key.name)
	for _, e := range m.large[h] {
		pacer.Step(poller)
		if e.key.scope == key.scope && e.key.param == key.param && poll.EqualString(poller, e.key.name, key.name) {
			return e.val
		}
	}
	return NoBinding
}

//go:noinline
func (m *polledScopeDeclMap) allocShort(poller poll.Poller) {
	m.short = poll.MakeMap[scopeDeclKey, BindingID](poller, 1)
}

func (m *polledScopeDeclMap) set(poller poll.Poller, pacer *poll.Pacer, key scopeDeclKey, val BindingID) {
	if len(key.name) > maxDirectKeyBytes {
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
			poll.BeforeAllocFor[mapEntry[scopeDeclKey, BindingID]](poller, 1)
		}
	}
	if poller != nil {
		pacer.Steps(poller, max(1, len(key.name)))
	}
}

//go:noinline
func (m *polledScopeDeclMap) setLarge(poller poll.Poller, pacer *poll.Pacer, key scopeDeclKey, val BindingID) {
	h := hashLargeString(poller, pacer, key.name)
	if m.large == nil {
		m.large = poll.MakeMap[uint64, []mapEntry[scopeDeclKey, BindingID]](poller, 1)
	}
	bucket := m.large[h]
	for i := range bucket {
		pacer.Step(poller)
		if bucket[i].key.scope == key.scope && bucket[i].key.param == key.param && poll.EqualString(poller, bucket[i].key.name, key.name) {
			bucket[i].val = val
			return
		}
	}
	if len(bucket) == 0 {
		poll.BeforeAllocFor[hashBucketEntry[mapEntry[scopeDeclKey, BindingID]]](poller, 1)
	}
	m.large[h] = poll.Append(poller, bucket, mapEntry[scopeDeclKey, BindingID]{
		key: key,
		val: val,
	})
	m.n++
}

func setPolledMap[K comparable, V any](poller poll.Poller, m *map[K]V, key K, val V) {
	if *m == nil {
		*m = poll.MakeMap[K, V](poller, 1)
	}
	before := len(*m)
	(*m)[key] = val
	if len(*m) > before {
		poll.BeforeAllocFor[mapEntry[K, V]](poller, 1)
	}
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler

import (
	"github.com/hajimehoshi/ekuma/internal/poll"
)

// maxDirectKeyBytes is the maximum byte length of a string key stored directly in a Go map.
const maxDirectKeyBytes = poll.Interval

type mapEntry[K any, V any] struct {
	key K
	val V
}

type hashBucketEntry[E any] struct {
	hash   uint64
	bucket []E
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
	h := poll.HashBytes(poller, pacer, key)
	for _, e := range m.m[h] {
		pacer.Step(poller)
		if poll.EqualBytes(poller, e.key, key) {
			return e.val, true
		}
	}
	var zero V
	return zero, false
}

func (m *polledBytesMap[V]) set(poller poll.Poller, pacer *poll.Pacer, key []byte, val V) {
	h := poll.HashBytes(poller, pacer, key)
	if m.m == nil {
		m.m = poll.MakeMap[uint64, []mapEntry[[]byte, V]](poller, 1)
	}
	bucket := m.m[h]
	for i := range bucket {
		pacer.Step(poller)
		if poll.EqualBytes(poller, bucket[i].key, key) {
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
	h := poll.HashString(poller, pacer, key.name)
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
	h := poll.HashString(poller, pacer, key.name)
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

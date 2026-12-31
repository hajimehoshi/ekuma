// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp

import (
	"hash/maphash"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

var regexpHashSeed = maphash.MakeSeed()

// maxDirectStrKeyRunes is the maximum rune length of a v-flag class string stored directly
// as a Go map key. Its encoded 3-byte-per-rune key stays below poll.Interval bytes.
const maxDirectStrKeyRunes = poll.Interval / 4

// maxDirectNameKeyBytes is the maximum byte length of a capture group name stored directly
// as a Go map key. Longer names use a chunked content hash so lookups and inserts poll.
const maxDirectNameKeyBytes = poll.Interval

type strMapEntry struct {
	k string
	v []rune
}

type strLargeBucketEntry struct {
	k uint64
	v [][]rune
}

// strSet holds distinct rune sequences for v-flag UnicodeSets character classes while keeping
// map hashing, key comparison, and allocation charging bounded by poll.Interval.
type strSet struct {
	short map[string][]rune
	large map[uint64][][]rune
	n     int
}

func (m strSet) len() int {
	return m.n
}

func strKey(s []rune, poller poll.Poller, pacer *poll.Pacer) string {
	b := poll.MakeSliceCap[byte](poller, 0, 3*len(s))
	for _, c := range s {
		pacer.Step(poller)
		b = append(b, byte(c>>16), byte(c>>8), byte(c))
	}
	poll.BeforeAllocBytes(poller, int64(len(b)))
	return string(b)
}

func hashRunes(poller poll.Poller, pacer *poll.Pacer, s []rune) uint64 {
	var h maphash.Hash
	h.SetSeed(regexpHashSeed)
	var buf [255]byte
	for i := 0; i < len(s); {
		n := min(len(s)-i, len(buf)/3)
		for j := range n {
			c := s[i+j]
			buf[3*j] = byte(c >> 16)
			buf[3*j+1] = byte(c >> 8)
			buf[3*j+2] = byte(c)
		}
		h.Write(buf[:3*n])
		pacer.Steps(poller, 3*n)
		i += n
	}
	return h.Sum64()
}

func equalRunes(poller poll.Poller, pacer *poll.Pacer, a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for off := 0; off < len(a); {
		chunk := min(len(a)-off, maxDirectStrKeyRunes)
		pacer.Steps(poller, chunk)
		if !slices.Equal(a[off:off+chunk], b[off:off+chunk]) {
			return false
		}
		off += chunk
	}
	return true
}

func (m *strSet) add(poller poll.Poller, pacer *poll.Pacer, s []rune) {
	if len(s) <= maxDirectStrKeyRunes {
		k := strKey(s, poller, pacer)
		pacer.Steps(poller, max(1, len(k)))
		if m.short == nil {
			m.short = poll.MakeMap[string, []rune](poller, 1)
		}
		if _, ok := m.short[k]; !ok {
			poll.BeforeAllocFor[strMapEntry](poller, 1)
			m.n++
		}
		m.short[k] = s
		return
	}
	h := hashRunes(poller, pacer, s)
	m.addLargeHash(poller, pacer, h, s)
}

func (m *strSet) addLargeHash(poller poll.Poller, pacer *poll.Pacer, h uint64, s []rune) {
	if m.large == nil {
		m.large = poll.MakeMap[uint64, [][]rune](poller, 1)
	}
	bucket := m.large[h]
	for i, existing := range bucket {
		pacer.Step(poller)
		if equalRunes(poller, pacer, existing, s) {
			bucket[i] = s
			return
		}
	}
	if len(bucket) == 0 {
		poll.BeforeAllocFor[strLargeBucketEntry](poller, 1)
	}
	m.large[h] = poll.Append(poller, bucket, s)
	m.n++
}

func (m strSet) hasLarge(poller poll.Poller, pacer *poll.Pacer, h uint64, s []rune) bool {
	for _, existing := range m.large[h] {
		pacer.Step(poller)
		if equalRunes(poller, pacer, existing, s) {
			return true
		}
	}
	return false
}

type nameMapEntry[V any] struct {
	key wtf8.String
	val V
}

type nameMapLargeBucket[V any] struct {
	k uint64
	v []nameMapEntry[V]
}

// nameMap maps capture group names to V while keeping map hashing, key comparison, and
// allocation charging bounded by poll.Interval.
type nameMap[V any] struct {
	short map[wtf8.String]V
	large map[uint64][]nameMapEntry[V]
	n     int
}

func hashLargeName(poller poll.Poller, pacer *poll.Pacer, name wtf8.String) uint64 {
	var h maphash.Hash
	h.SetSeed(regexpHashSeed)
	for len(name) > poll.Interval {
		h.WriteString(string(name[:poll.Interval]))
		name = name[poll.Interval:]
		if poller != nil {
			poller.Poll()
		}
	}
	if len(name) > 0 {
		h.WriteString(string(name))
		pacer.Steps(poller, len(name))
	}
	return h.Sum64()
}

func (m *nameMap[V]) get(poller poll.Poller, pacer *poll.Pacer, name wtf8.String) (V, bool) {
	if len(name) <= maxDirectNameKeyBytes {
		pacer.Steps(poller, max(1, len(name)))
		v, ok := m.short[name]
		return v, ok
	}
	if len(m.large) == 0 {
		var zero V
		return zero, false
	}
	h := hashLargeName(poller, pacer, name)
	for _, e := range m.large[h] {
		pacer.Step(poller)
		if poll.EqualString(poller, e.key, name) {
			return e.val, true
		}
	}
	var zero V
	return zero, false
}

func (m *nameMap[V]) set(poller poll.Poller, pacer *poll.Pacer, name wtf8.String, val V) {
	if len(name) <= maxDirectNameKeyBytes {
		pacer.Steps(poller, max(1, len(name)))
		if m.short == nil {
			m.short = poll.MakeMap[wtf8.String, V](poller, 1)
		}
		if _, ok := m.short[name]; !ok {
			poll.BeforeAllocFor[nameMapEntry[V]](poller, 1)
			m.n++
		}
		m.short[name] = val
		return
	}
	h := hashLargeName(poller, pacer, name)
	if m.large == nil {
		m.large = poll.MakeMap[uint64, []nameMapEntry[V]](poller, 1)
	}
	bucket := m.large[h]
	for i := range bucket {
		pacer.Step(poller)
		if poll.EqualString(poller, bucket[i].key, name) {
			bucket[i].val = val
			return
		}
	}
	if len(bucket) == 0 {
		poll.BeforeAllocFor[nameMapLargeBucket[V]](poller, 1)
	}
	m.large[h] = poll.Append(poller, bucket, nameMapEntry[V]{
		key: name,
		val: val,
	})
	m.n++
}

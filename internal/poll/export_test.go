// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package poll

var (
	MergeChunkBounds = mergeChunkBounds
	ChunkEnd         = chunkEnd
)

const (
	MaxMapInitBytes         = maxMapInitBytes
	MaxDirectStringKeyBytes = maxDirectStringKeyBytes
)

func StringMapLargeLen[K ~string, V any](m *StringMap[K, V]) int {
	return len(m.large)
}

func MapInitHint[K comparable, V any](n int) int {
	return mapInitHint[K, V](n)
}

func StringMapGetLargeHash[K ~string, V any](m *StringMap[K, V], poller Poller, pacer *Pacer, h uint64, key K) (V, bool) {
	return m.getLargeHash(poller, pacer, h, key)
}

func StringMapSetLargeHash[K ~string, V any](m *StringMap[K, V], poller Poller, pacer *Pacer, h uint64, key K, val V) {
	m.setLargeHash(poller, pacer, h, key, val)
}

func StringMapDeleteLargeHash[K ~string, V any](m *StringMap[K, V], poller Poller, pacer *Pacer, h uint64, key K) {
	m.deleteLargeHash(poller, pacer, h, key)
}

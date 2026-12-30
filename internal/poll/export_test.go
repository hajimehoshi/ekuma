// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package poll

var (
	MergeChunkBounds = mergeChunkBounds
	ChunkEnd         = chunkEnd
)

const MaxMapInitBytes = maxMapInitBytes

func MapInitHint[K comparable, V any](n int) int {
	return mapInitHint[K, V](n)
}

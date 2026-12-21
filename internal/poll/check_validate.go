// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ekumavalidate

package poll

import "fmt"

func checkSpan[T any](s []T) {
	if limit := ChunkFor[T](); len(s) > limit {
		panic(fmt.Sprintf("poll: Span length %d exceeds %d", len(s), limit))
	}
}

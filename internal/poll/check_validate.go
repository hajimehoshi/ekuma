// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ekumavalidate

package poll

import "fmt"

func (boundedPoller) Poll() {
	panic("poll: Bounded poller reached Poll (work or range exceeded single interval/chunk)")
}

func checkSpan[T any](s []T) {
	if limit := ChunkFor[T](); len(s) > limit {
		panic(fmt.Sprintf("poll: Span length %d exceeds %d", len(s), limit))
	}
}

func checkBoundedWork(bytes int) {
	if bytes > Interval {
		panic(fmt.Sprintf("poll: Bounded Work bytes %d exceeds Interval %d", bytes, Interval))
	}
}

func checkBoundedAllocBytes(bytes int64) {
	if bytes > Interval {
		panic(fmt.Sprintf("poll: Bounded BeforeAllocBytes %d exceeds Interval %d", bytes, Interval))
	}
}

func checkBoundedAllocElems(n int64, elemSize int) {
	if elemSize < 1 {
		elemSize = 1
	}
	if n > int64(Interval)/int64(elemSize) {
		panic(fmt.Sprintf("poll: Bounded BeforeAllocFor elements %d (size %d) exceeds Interval %d", n, elemSize, Interval))
	}
}

func checkBoundedChunk(n, chunk int) {
	if n > chunk {
		panic(fmt.Sprintf("poll: Bounded bulk length %d exceeds chunk %d", n, chunk))
	}
}

func checkBoundedStringCompare(n int) {
	if n > Interval {
		panic(fmt.Sprintf("poll: Bounded string compare length %d exceeds Interval %d", n, Interval))
	}
}

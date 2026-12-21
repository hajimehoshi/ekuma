// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ekumavalidate

package limits

import (
	"fmt"
	"math"
)

func checkNarrowInt[T ~int64 | ~uint64 | ~uint32](n T) {
	if n < 0 {
		if int64(n) < math.MinInt {
			panic(fmt.Sprintf("limits: NarrowInt underflow: %v", n))
		}
		return
	}
	if uint64(n) > math.MaxInt {
		panic(fmt.Sprintf("limits: NarrowInt overflow: %v", n))
	}
}

func checkClampBounds(lo, hi int) {
	if lo > hi {
		panic(fmt.Sprintf("limits: ClampInt invalid bounds [%d, %d]", lo, hi))
	}
}

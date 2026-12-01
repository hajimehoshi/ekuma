// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler

import (
	"math"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/ast"
)

func TestConstantPoolZeroAndNaN(t *testing.T) {
	run := func(t *testing.T, preload int) {
		c := newCompiler(&ast.Program{}, "test.js")
		defer c.release()
		f := c.newFn(nil, nil, "f")
		for i := range preload {
			f.constNum(float64(i + 1))
		}
		posZero := f.constNum(0)
		negZero := f.constNum(math.Copysign(0, -1))
		nan1 := f.constNum(math.NaN())
		nan2Bits := uint64(0x7ff8000000000002)
		if math.Float64bits(math.NaN()) == nan2Bits {
			nan2Bits = 0x7ff8000000000003
		}
		nan2 := f.constNum(math.Float64frombits(nan2Bits))

		if got := f.constNum(0); got != posZero {
			t.Errorf("+0 did not deduplicate: got %d, want %d", got, posZero)
		}
		if got := f.constNum(math.Copysign(0, -1)); got != negZero {
			t.Errorf("-0 did not deduplicate: got %d, want %d", got, negZero)
		}
		if posZero == negZero {
			t.Errorf("+0 and -0 collided at index %d", posZero)
		}
		if got := f.constNum(math.NaN()); got != nan1 {
			t.Errorf("NaN did not deduplicate: got %d, want %d", got, nan1)
		}
		if got := f.constNum(math.Float64frombits(nan2Bits)); got != nan2 {
			t.Errorf("second NaN bit pattern did not deduplicate: got %d, want %d", got, nan2)
		}
		if nan1 == nan2 {
			t.Errorf("distinct NaN bit patterns collided at index %d", nan1)
		}

		bf := f.finish()
		if got := math.Float64bits(bf.Consts[posZero].Num); got != math.Float64bits(0) {
			t.Errorf("+0 bits: got %#x, want %#x", got, math.Float64bits(0))
		}
		if got := math.Float64bits(bf.Consts[negZero].Num); got != math.Float64bits(math.Copysign(0, -1)) {
			t.Errorf("-0 bits: got %#x, want %#x", got, math.Float64bits(math.Copysign(0, -1)))
		}
		if got := math.Float64bits(bf.Consts[nan1].Num); got != math.Float64bits(math.NaN()) {
			t.Errorf("NaN bits: got %#x, want %#x", got, math.Float64bits(math.NaN()))
		}
		if got := math.Float64bits(bf.Consts[nan2].Num); got != nan2Bits {
			t.Errorf("second NaN bits: got %#x, want %#x", got, nan2Bits)
		}
	}
	t.Run("scanned", func(t *testing.T) {
		run(t, 0)
	})
	t.Run("mapped", func(t *testing.T) {
		run(t, maxScanned+4)
	})
}

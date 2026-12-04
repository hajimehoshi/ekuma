// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package bytecode_test

import (
	"slices"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
)

func TestMayWrite(t *testing.T) {
	const numRegs = 6
	for _, tc := range []struct {
		name string
		in   bytecode.Instr
		want []int
	}{
		{
			name: "one register",
			in: bytecode.Instr{
				Op: bytecode.OpMove,
				A:  1,
				B:  2,
			},
			want: []int{1},
		},
		{
			name: "through the last register",
			in: bytecode.Instr{
				Op: bytecode.OpCall,
				A:  0,
				B:  2,
			},
			want: []int{0, 4, 5},
		},
		{
			name: "no register",
			in: bytecode.Instr{
				Op: bytecode.OpReturn,
				A:  1,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []int
			for r := range numRegs {
				if bytecode.MayWrite([]bytecode.Instr{tc.in}, 0, r) {
					got = append(got, r)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHandlerCovers(t *testing.T) {
	h := bytecode.Handler{
		Start: 1,
		End:   3,
	}
	for pc, want := range []bool{false, true, true, false} {
		if got := h.Covers(pc); got != want {
			t.Errorf("pc %d: got %t, want %t", pc, got, want)
		}
	}
}

func TestMayReadWriteRange(t *testing.T) {
	code := []bytecode.Instr{
		{Op: bytecode.OpMove, A: 1, B: 0},
		{Op: bytecode.OpInstanceof, A: 2, B: 1, C: 0},
		{Op: bytecode.OpExtra, A: 0},
		{Op: bytecode.OpAdd, A: 3, B: 1, C: 2},
	}
	if !bytecode.MayWriteRange(code, 0, len(code), 1) || !bytecode.MayWriteRange(code, 0, len(code), 2) || !bytecode.MayWriteRange(code, 0, len(code), 3) {
		t.Error("MayWriteRange missed a written register across OpExtra")
	}
	if bytecode.MayWriteRange(code, 0, len(code), 0) {
		t.Error("MayWriteRange reported read-only register 0 as written")
	}
	if bytecode.MayWriteRange(code, 1, 3, 1) {
		t.Error("MayWriteRange reported register 1 as written in [1:3)")
	}
	if !bytecode.MayReadRange(code, 1, len(code), 2) {
		t.Error("MayReadRange missed register 2 read after OpExtra")
	}
	if bytecode.MayReadRange(code, 0, 3, 3) {
		t.Error("MayReadRange reported register 3 as read in [0:3)")
	}
}

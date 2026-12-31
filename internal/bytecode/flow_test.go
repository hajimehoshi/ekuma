// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package bytecode_test

import (
	"math"
	"slices"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/poll"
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

func TestCanContinueAt(t *testing.T) {
	code := []bytecode.Instr{
		{Op: bytecode.OpGetPropChain, A: 1, B: 0, C: 0},
		{Op: bytecode.OpGetProp, A: 2, B: 1, C: 1},
		{Op: bytecode.OpReturn, A: 2},
		{Op: bytecode.OpIncGetIndex, A: 1, B: 1},
	}
	for _, tc := range []struct {
		name string
		pc   int
		to   int
		want bool
	}{
		{
			name: "next",
			pc:   0,
			to:   1,
			want: true,
		},
		{
			name: "skip",
			pc:   0,
			to:   2,
			want: true,
		},
		{
			name: "beyond the skip",
			pc:   0,
			to:   3,
			want: false,
		},
		{
			name: "no skip after FlowNext",
			pc:   1,
			to:   3,
			want: false,
		},
		{
			name: "skip past the end",
			pc:   3,
			to:   5,
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := bytecode.CanContinueAt(code, tc.pc, tc.to); got != tc.want {
				t.Errorf("CanContinueAt(code, %d, %d) = %t, want %t", tc.pc, tc.to, got, tc.want)
			}
		})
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

func TestTrimClear(t *testing.T) {
	t.Run("AssignedBeforeRead", func(t *testing.T) {
		f := &bytecode.Func{
			NumParams: 1,
			NumClear:  3,
			NumRegs:   4,
			Code: []bytecode.Instr{
				{Op: bytecode.OpLoadInt, A: 1, B: 10},
				{Op: bytecode.OpAdd, A: 2, B: 0, C: 1},
				{Op: bytecode.OpReturn, A: 2},
			},
		}
		if got := bytecode.TrimClear(nil, f, 1); got != 1 {
			t.Fatalf("TrimClear = %d, want 1", got)
		}
	})

	t.Run("ReadBeforeWriteKept", func(t *testing.T) {
		f := &bytecode.Func{
			NumParams: 1,
			NumClear:  3,
			NumRegs:   4,
			Code: []bytecode.Instr{
				{Op: bytecode.OpAdd, A: 1, B: 0, C: 2},
				{Op: bytecode.OpReturn, A: 1},
			},
		}
		if got := bytecode.TrimClear(nil, f, 1); got != 3 {
			t.Fatalf("TrimClear = %d, want 3", got)
		}
	})

	t.Run("ReadAtSkipTargetKept", func(t *testing.T) {
		f := &bytecode.Func{
			NumParams: 1,
			NumClear:  3,
			NumRegs:   4,
			Code: []bytecode.Instr{
				{Op: bytecode.OpGetPropChain, A: 1, B: 0, C: 0},
				{Op: bytecode.OpReturn, A: 1},
				{Op: bytecode.OpReturn, A: 2},
			},
		}
		if got := bytecode.TrimClear(nil, f, 1); got != 3 {
			t.Errorf("TrimClear = %d, want 3", got)
		}
	})

	t.Run("WrittenBySkippedInstructionTrimmed", func(t *testing.T) {
		f := &bytecode.Func{
			NumParams: 1,
			NumClear:  3,
			NumRegs:   4,
			Code: []bytecode.Instr{
				{Op: bytecode.OpGetPropChain, A: 1, B: 0, C: 0},
				{Op: bytecode.OpGetProp, A: 2, B: 1, C: 1},
				{Op: bytecode.OpReturn, A: 2},
			},
		}
		if got := bytecode.TrimClear(nil, f, 1); got != 1 {
			t.Errorf("TrimClear = %d, want 1", got)
		}
	})

	t.Run("StringCheckedByToStringKept", func(t *testing.T) {
		f := &bytecode.Func{
			NumParams: 1,
			NumClear:  3,
			NumRegs:   4,
			Code: []bytecode.Instr{
				{Op: bytecode.OpToString, A: 2, B: 0, C: 1},
				{Op: bytecode.OpReturn, A: 2},
			},
		}
		if got := bytecode.TrimClear(nil, f, 1); got != 2 {
			t.Errorf("TrimClear = %d, want 2", got)
		}
	})

	t.Run("CapturedByClosureKept", func(t *testing.T) {
		f := &bytecode.Func{
			NumParams: 1,
			NumClear:  2,
			NumRegs:   3,
			Protos: []*bytecode.Func{
				{Upvals: []bytecode.UpvalDesc{{Local: true, Index: 1}}},
			},
			Code: []bytecode.Instr{
				{Op: bytecode.OpLoadInt, A: 1, B: 1},
				{Op: bytecode.OpReturn, A: 1},
			},
		}
		if got := bytecode.TrimClear(nil, f, 1); got != 2 {
			t.Fatalf("TrimClear = %d, want 2", got)
		}
	})

	t.Run("ReadInHandlerKept", func(t *testing.T) {
		f := &bytecode.Func{
			NumParams: 1,
			NumClear:  2,
			NumRegs:   3,
			Handlers: []bytecode.Handler{
				{Start: 0, End: 2, Target: 2, Reg: 2},
			},
			Code: []bytecode.Instr{
				{Op: bytecode.OpCallUndef, A: 1, B: 0, C: 0},
				{Op: bytecode.OpReturn, A: 1},
				{Op: bytecode.OpReturn, A: 1},
			},
		}
		if got := bytecode.TrimClear(nil, f, 1); got != 2 {
			t.Fatalf("TrimClear = %d, want 2", got)
		}
	})

	t.Run("EvalScopeConservative", func(t *testing.T) {
		f := &bytecode.Func{
			NumParams: 1,
			NumClear:  2,
			NumRegs:   3,
			Code: []bytecode.Instr{
				{Op: bytecode.OpEvalScope, A: 0},
				{Op: bytecode.OpLoadInt, A: 1, B: 1},
				{Op: bytecode.OpReturn, A: 1},
			},
		}
		if got := bytecode.TrimClear(nil, f, 1); got != 2 {
			t.Errorf("TrimClear = %d, want 2", got)
		}
	})

	t.Run("ResolveNameConservative", func(t *testing.T) {
		f := &bytecode.Func{
			NumParams: 1,
			NumClear:  2,
			NumRegs:   3,
			Code: []bytecode.Instr{
				{Op: bytecode.OpResolveName, A: 1, B: 0, C: 1},
				{Op: bytecode.OpReturn, A: 1},
			},
		}
		if got := bytecode.TrimClear(nil, f, 1); got != 2 {
			t.Errorf("TrimClear = %d, want 2", got)
		}
	})

	t.Run("EvalEnvConservative", func(t *testing.T) {
		f := &bytecode.Func{
			NumParams: 1,
			NumClear:  2,
			NumRegs:   3,
			Code: []bytecode.Instr{
				{Op: bytecode.OpEvalEnv, A: 1, B: 0, C: -1},
				{Op: bytecode.OpReturn, A: 1},
			},
		}
		if got := bytecode.TrimClear(nil, f, 1); got != 2 {
			t.Errorf("TrimClear = %d, want 2", got)
		}
	})

	t.Run("NestedHandlers", func(t *testing.T) {
		// Inner handler covers [1, 3) and reads reg 2; outer covers [0, 4) and reads reg 1.
		// pc 0 assigns reg 2, so reg 2 is overwritten before entering the inner handler,
		// while reg 1 is live at pc 0 via the outer handler.
		f := &bytecode.Func{
			NumParams: 1,
			NumClear:  3,
			NumRegs:   4,
			Handlers: []bytecode.Handler{
				{Start: 1, End: 3, Target: 4, Reg: 3},
				{Start: 0, End: 4, Target: 5, Reg: 3},
			},
			Code: []bytecode.Instr{
				{Op: bytecode.OpLoadInt, A: 2, B: 1},
				{Op: bytecode.OpCallUndef, A: 1, B: 0, C: 0},
				{Op: bytecode.OpReturn, A: 1},
				{Op: bytecode.OpReturn, A: 1},
				{Op: bytecode.OpReturn, A: 2},
				{Op: bytecode.OpReturn, A: 1},
			},
		}
		if got := bytecode.TrimClear(nil, f, 1); got != 2 {
			t.Errorf("TrimClear = %d, want 2", got)
		}
	})

	t.Run("PollStops", func(t *testing.T) {
		const n = 3000
		code := make([]bytecode.Instr, n+1)
		handlers := make([]bytecode.Handler, n)
		for i := range n {
			code[i] = bytecode.Instr{Op: bytecode.OpLoadInt, A: 1, B: int32(i)}
			handlers[i] = bytecode.Handler{Start: int32(i), End: int32(i + 1), Target: n, Reg: 2}
		}
		code[n] = bytecode.Instr{Op: bytecode.OpReturn, A: 1}
		f := &bytecode.Func{
			NumParams: 1,
			NumClear:  2,
			NumRegs:   3,
			Code:      code,
			Handlers:  handlers,
		}
		type stop struct{}
		var polls int
		var stopped bool
		func() {
			defer func() {
				if r := recover(); r == (stop{}) {
					stopped = true
				} else if r != nil {
					panic(r)
				}
			}()
			bytecode.TrimClear(poll.Func(func() {
				polls++
				panic(stop{})
			}), f, 1)
		}()
		if !stopped || polls == 0 {
			t.Errorf("stopped=%v polls=%d, want stopped=true and polls>0", stopped, polls)
		}
	})
}

func TestFlowRegisterRangeOverflow(t *testing.T) {
	code := []bytecode.Instr{
		{
			Op: bytecode.OpConcat,
			A:  0,
			B:  3,
			C:  math.MaxInt32 - 1,
		},
		{
			Op: bytecode.OpReturn,
			A:  0,
		},
	}
	for _, r := range []int{3, 4, 7} {
		if !bytecode.MayRead(code, 0, r) {
			t.Errorf("MayRead(OpConcat{B:3, C:MaxInt32-1}, %d) = false, want true", r)
		}
	}
	if bytecode.MayRead(code, 0, 2) {
		t.Error("MayRead(OpConcat{B:3, C:MaxInt32-1}, 2) = true, want false")
	}

	f := &bytecode.Func{
		NumParams: 1,
		NumClear:  5,
		NumRegs:   6,
		Code:      code,
	}
	if got := bytecode.TrimClear(nil, f, 1); got < 5 {
		t.Errorf("TrimClear = %d, want >= 5", got)
	}
}

func TestMarkFusionsStripsInvalidFlagsAndValidates(t *testing.T) {
	tests := []struct {
		name      string
		numRegs   int
		code      []bytecode.Instr
		wantFlags bytecode.InstrFlags
	}{
		{
			name:    "OpCall_unused_mismatch",
			numRegs: 4,
			code: []bytecode.Instr{
				{Op: bytecode.OpCall, A: 0, B: 1, C: 0, Flags: bytecode.FlagUnusedResult},
				{Op: bytecode.OpReturn, A: 0},
			},
		},
		{
			name:    "OpCallUndef_unused_mismatch",
			numRegs: 4,
			code: []bytecode.Instr{
				{Op: bytecode.OpCallUndef, A: 0, B: 1, C: 0, Flags: bytecode.FlagUnusedResult},
				{Op: bytecode.OpReturn, A: 0},
			},
		},
		{
			name:    "OpCallCall_unused_mismatch",
			numRegs: 4,
			code: []bytecode.Instr{
				{Op: bytecode.OpCallCall, A: 0, B: 1, C: 0, Flags: bytecode.FlagUnusedResult},
				{Op: bytecode.OpReturn, A: 0},
			},
		},
		{
			name:    "OpCall_unused_kept_when_valid",
			numRegs: 4,
			code: []bytecode.Instr{
				{Op: bytecode.OpCall, A: 1, B: 1, C: 0, Flags: bytecode.FlagUnusedResult},
				{Op: bytecode.OpReturn, A: 0},
			},
			wantFlags: bytecode.FlagUnusedResult,
		},
		{
			name:    "OpMove_unused_unsupported",
			numRegs: 3,
			code: []bytecode.Instr{
				{Op: bytecode.OpMove, A: 1, B: 0, Flags: bytecode.FlagUnusedResult},
				{Op: bytecode.OpReturn, A: 1},
			},
		},
		{
			name:    "OpAdd_accumulate_mismatch",
			numRegs: 4,
			code: []bytecode.Instr{
				{Op: bytecode.OpAdd, A: 2, B: 0, C: 1, Flags: bytecode.FlagAccumulate},
				{Op: bytecode.OpReturn, A: 2},
			},
		},
		{
			name:    "OpMulAddAcc_accumulate_kept",
			numRegs: 4,
			code: []bytecode.Instr{
				{Op: bytecode.OpMulAddAcc, A: 2, B: 0, C: 1, Flags: bytecode.FlagAccumulate},
				{Op: bytecode.OpReturn, A: 2},
			},
			wantFlags: bytecode.FlagAccumulate,
		},
		{
			name:    "OpSub_accumulate_unsupported",
			numRegs: 4,
			code: []bytecode.Instr{
				{Op: bytecode.OpSub, A: 0, B: 0, C: 1, Flags: bytecode.FlagAccumulate},
				{Op: bytecode.OpReturn, A: 0},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &bytecode.Func{
				NumRegs: tc.numRegs,
				Code:    tc.code,
			}
			f.MarkFusions(nil)
			if got := f.Code[0].Flags; got != tc.wantFlags {
				t.Errorf("Code[0].Flags = %#x, want %#x", uint8(got), uint8(tc.wantFlags))
			}
			if err := f.Validate(); err != nil {
				t.Errorf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestTrimClearSuperInstructions(t *testing.T) {
	tests := []struct {
		name      string
		code      []bytecode.Instr
		wantClear int
	}{
		{
			name: "OpMulAdd writes destination unconditionally",
			code: []bytecode.Instr{
				{Op: bytecode.OpMulAdd, A: 3, B: 0, C: 1},
				{Op: bytecode.OpExtra, A: 0, B: 0},
				{Op: bytecode.OpReturn, A: 3},
			},
			wantClear: 2,
		},
		{
			name: "OpMulSub writes destination unconditionally",
			code: []bytecode.Instr{
				{Op: bytecode.OpMulSub, A: 3, B: 0, C: 1},
				{Op: bytecode.OpExtra, A: 0},
				{Op: bytecode.OpReturn, A: 3},
			},
			wantClear: 2,
		},
		{
			name: "OpMulAddAcc reads accumulator before writing",
			code: []bytecode.Instr{
				{Op: bytecode.OpMulAddAcc, A: 3, B: 0, C: 1},
				{Op: bytecode.OpReturn, A: 3},
			},
			wantClear: 4,
		},
		{
			name: "OpBitAndShlAdd reads accumulator before writing",
			code: []bytecode.Instr{
				{Op: bytecode.OpBitAndShlAdd, A: 3, B: 0, C: 0xff},
				{Op: bytecode.OpExtra, A: 8, B: 0},
				{Op: bytecode.OpReturn, A: 3},
			},
			wantClear: 4,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &bytecode.Func{
				NumParams: 2,
				NumClear:  4,
				NumRegs:   4,
				Code:      tc.code,
			}
			if got := bytecode.TrimClear(nil, f, 2); got != tc.wantClear {
				t.Errorf("TrimClear = %d, want %d", got, tc.wantClear)
			}
		})
	}
}

func TestFusionStepFlags(t *testing.T) {
	f := bytecode.Func{
		Code: []bytecode.Instr{
			{
				Op: bytecode.OpShrK,
				A:  1,
			},
			{
				Op: bytecode.OpShrK,
				A:  2,
			},
			{
				Op: bytecode.OpAdd,
				A:  1,
				B:  1,
				C:  2,
			},
			{
				Op: bytecode.OpInstanceof,
			},
			{
				Op: bytecode.OpExtra,
			},
			{
				Op: bytecode.OpJumpIf,
			},
			{
				Op: bytecode.OpGetPropChain,
				A:  1,
			},
			{
				Op: bytecode.OpGetProp,
				B:  1,
			},
		},
	}
	if bytecode.CanFuseTriple(f.Code, 0) || bytecode.CanFusePair(f.Code, 1) || bytecode.CanFusePair(f.Code, 3) {
		t.Error("unmarked instructions permit a fused step")
	}
	f.MarkFusions(nil)
	if !bytecode.CanFuseTriple(f.Code, 0) || !bytecode.CanFusePair(f.Code, 1) || !bytecode.CanFusePair(f.Code, 3) {
		t.Error("marked instructions reject a fused step")
	}
	if f.Code[6].FuseNext() || !bytecode.CanFusePair(f.Code, 6) {
		t.Error("OpGetPropChain must be coupled without FlagFuseNext")
	}
}

func TestMarkReadsAdditive(t *testing.T) {
	code := []bytecode.Instr{
		{
			Op: bytecode.OpSuperSpread,
			A:  0,
			B:  1,
			C:  1,
		},
	}

	// Pre-existing bit at B+2 (reg 3) must not be cleared by OpSuperSpread(C=1).
	dst := []uint64{1 << 3}
	bytecode.MarkReads(code, 0, dst, 8)
	const wantWithExisting = (1 << 1) | (1 << 2) | (1 << 3)
	if dst[0] != wantWithExisting {
		t.Errorf("MarkReads with pre-existing bit 3: got %#b, want %#b", dst[0], wantWithExisting)
	}

	// Starting from empty bitset, OpSuperSpread(C=1) must not set bit B+2 (reg 3).
	empty := []uint64{0}
	bytecode.MarkReads(code, 0, empty, 8)
	const wantEmpty = (1 << 1) | (1 << 2)
	if empty[0] != wantEmpty {
		t.Errorf("MarkReads from empty bitset: got %#b, want %#b", empty[0], wantEmpty)
	}
}

func TestClearUnconditionalWrites(t *testing.T) {
	for _, tc := range []struct {
		name string
		code []bytecode.Instr
		want uint64
	}{
		{
			name: "OpGetMethod clears A and A+1",
			code: []bytecode.Instr{{Op: bytecode.OpGetMethod, A: 2, B: 0, C: 0}},
			want: ^uint64((1<<2)|(1<<3)) & 0xff,
		},
		{
			name: "OpForIn clears A and A+1",
			code: []bytecode.Instr{{Op: bytecode.OpForIn, A: 1, B: 0}},
			want: ^uint64((1<<1)|(1<<2)) & 0xff,
		},
		{
			name: "OpGetIterator clears A and A+1",
			code: []bytecode.Instr{{Op: bytecode.OpGetIterator, A: 4, B: 0, C: bytecode.IterSync}},
			want: ^uint64((1<<4)|(1<<5)) & 0xff,
		},
		{
			name: "OpAutoAccessor clears A, A+1, A+2",
			code: []bytecode.Instr{{Op: bytecode.OpAutoAccessor, A: 3, B: 0}},
			want: ^uint64((1<<3)|(1<<4)|(1<<5)) & 0xff,
		},
		{
			name: "OpRegExpMethod clears A and A+1",
			code: []bytecode.Instr{{Op: bytecode.OpRegExpMethod, A: 2, B: 0, C: 0}},
			want: ^uint64((1<<2)|(1<<3)) & 0xff,
		},
		{
			name: "OpIterCall clears A and A+1",
			code: []bytecode.Instr{{Op: bytecode.OpIterCall, A: 1, B: 5, C: 0}},
			want: ^uint64((1<<1)|(1<<2)) & 0xff,
		},
		{
			name: "OpIterReturn clears A, A+1, B, and B+1",
			code: []bytecode.Instr{{Op: bytecode.OpIterReturn, A: 1, B: 5}},
			want: ^uint64((1<<1)|(1<<2)|(1<<5)|(1<<6)) & 0xff,
		},
		{
			name: "OpGenFinally clears only A",
			code: []bytecode.Instr{{Op: bytecode.OpGenFinally, A: 2, B: 3}},
			want: ^uint64(1<<2) & 0xff,
		},
		{
			name: "OpDisposeStep clears only A, not conditional XA",
			code: []bytecode.Instr{
				{
					Op: bytecode.OpDisposeStep,
					A:  4,
					B:  1,
					C:  0,
				},
				{
					Op: bytecode.OpExtra,
					A:  5,
				},
			},
			want: ^uint64(1<<4) & 0xff,
		},
		{
			name: "OpGetSuper clears only A, not conditional C",
			code: []bytecode.Instr{
				{Op: bytecode.OpGetSuper, A: 1, B: 2, C: 3},
				{Op: bytecode.OpExtra, A: 4, B: 0},
			},
			want: ^uint64(1<<1) & 0xff,
		},
		{
			name: "OpIterRest clears A, B, and B+1",
			code: []bytecode.Instr{{Op: bytecode.OpIterRest, A: 1, B: 4}},
			want: ^uint64((1<<1)|(1<<4)|(1<<5)) & 0xff,
		},
		{
			name: "OpIterNext does not unconditionally clear A or B",
			code: []bytecode.Instr{{Op: bytecode.OpIterNext, A: 1, B: 4, C: 2}},
			want: 0xff,
		},
		{
			name: "OpForInNext does not unconditionally clear A or B",
			code: []bytecode.Instr{{Op: bytecode.OpForInNext, A: 1, B: 4, C: 2}},
			want: 0xff,
		},
		{
			name: "OpIterClose does not unconditionally clear A or A+1",
			code: []bytecode.Instr{{Op: bytecode.OpIterClose, A: 2, B: -1}},
			want: 0xff,
		},
		{
			name: "OpLoadUndef clears A",
			code: []bytecode.Instr{{Op: bytecode.OpLoadUndef, A: 3}},
			want: ^uint64(1<<3) & 0xff,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dst := []uint64{0xff}
			bytecode.ClearUnconditionalWrites(tc.code, 0, dst, 8)
			if dst[0] != tc.want {
				t.Errorf("got %#08b, want %#08b", dst[0], tc.want)
			}
			for r := range 8 {
				wantWrite := tc.want&(1<<uint(r)) == 0
				if got := bytecode.UnconditionallyWrites(tc.code, 0, r); got != wantWrite {
					t.Errorf("UnconditionallyWrites(reg %d) = %t, want %t", r, got, wantWrite)
				}
			}
		})
	}
}

func TestClearUnconditionalWritesFlowNextOrSkip(t *testing.T) {
	// Verify that FlowNextOrSkip pairs preserve conditional iterator writes (OpIterNext,
	// OpForInNext) and clear unconditional writes (OpGetProp) when skipped.
	for _, tc := range []struct {
		name      string
		code      []bytecode.Instr
		wantClear int
	}{
		{
			name: "OpIterNextPair skipping OpIterNext keeps A live",
			code: []bytecode.Instr{
				{
					Op: bytecode.OpIterNextPair,
					A:  1,
					B:  2,
					C:  4,
				},
				{
					Op: bytecode.OpExtra,
					A:  1,
				},
				{
					Op: bytecode.OpIterNext,
					A:  4,
					B:  2,
					C:  4,
				},
				{
					Op: bytecode.OpReturn,
					A:  4,
				},
				{
					Op: bytecode.OpReturn,
					A:  1,
				},
			},
			wantClear: 5,
		},
		{
			name: "OpForInNext does not trim register A before jump",
			code: []bytecode.Instr{
				{
					Op: bytecode.OpForIn,
					A:  1,
					B:  0,
				},
				{
					Op: bytecode.OpForInNext,
					A:  3,
					B:  1,
					C:  3,
				},
				{
					Op: bytecode.OpReturn,
					A:  3,
				},
				{
					Op: bytecode.OpReturn,
					A:  3,
				},
			},
			wantClear: 4,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &bytecode.Func{
				NumParams: 1,
				NumClear:  tc.wantClear,
				NumRegs:   tc.wantClear,
				Code:      tc.code,
			}
			if got := bytecode.TrimClear(nil, f, 1); got != tc.wantClear {
				t.Errorf("TrimClear = %d, want %d", got, tc.wantClear)
			}
		})
	}
}

func TestSuspendLiveMaskLookupAndValidate(t *testing.T) {
	f := &bytecode.Func{
		NumRegs:     4,
		IsGenerator: true,
		Code: []bytecode.Instr{
			{
				Op: bytecode.OpInitialYield,
			},
			{
				Op: bytecode.OpYield,
				A:  1,
				B:  0,
				C:  1,
			},
			{
				Op: bytecode.OpReturn,
				A:  0,
			},
		},
		SuspendPCs:    []int32{0, 1},
		SuspendStride: 1,
		SuspendLive:   []uint64{0b0011, 0b0001},
	}
	if err := f.Validate(); err != nil {
		t.Errorf("Validate() = %v, want nil", err)
	}
	if got := f.SuspendLiveMask(0); len(got) != 1 || got[0] != 0b0011 {
		t.Errorf("SuspendLiveMask(0) = %v, want [3]", got)
	}
	if got := f.SuspendLiveMask(1); len(got) != 1 || got[0] != 0b0001 {
		t.Errorf("SuspendLiveMask(1) = %v, want [1]", got)
	}
	if got := f.SuspendLiveMask(2); got != nil {
		t.Errorf("SuspendLiveMask(2) = %v, want nil", got)
	}

	// Setting a bit at or above OpYield's ceiling C must fail validation.
	badCeiling := *f
	badCeiling.SuspendLive = []uint64{0b0011, 0b0010}
	if err := badCeiling.Validate(); err == nil {
		t.Error("Validate() with bit >= ceiling succeeded, want error")
	}

	// Non-monotonic SuspendPCs must fail validation.
	badOrder := *f
	badOrder.SuspendPCs = []int32{1, 0}
	if err := badOrder.Validate(); err == nil {
		t.Error("Validate() with unsorted SuspendPCs succeeded, want error")
	}
}

func TestOpRegExpArgReads(t *testing.T) {
	// When A == C+2 (first argument), A is not read.
	argCode := []bytecode.Instr{{Op: bytecode.OpRegExpArg, A: 4, B: 0, C: 2}}
	if bytecode.MayRead(argCode, 0, 4) {
		t.Error("MayRead(OpRegExpArg A=C+2, A) = true, want false")
	}
	if !bytecode.MayRead(argCode, 0, 2) {
		t.Error("MayRead(OpRegExpArg A=C+2, C) = false, want true")
	}
	dst := []uint64{0}
	bytecode.MarkReads(argCode, 0, dst, 8)
	if dst[0] != 1<<2 {
		t.Errorf("MarkReads(OpRegExpArg A=C+2) = %#b, want %#b", dst[0], uint64(1<<2))
	}

	// When A == C+1 (this value), both A and C are read.
	thisCode := []bytecode.Instr{{Op: bytecode.OpRegExpArg, A: 3, B: 0, C: 2}}
	if !bytecode.MayRead(thisCode, 0, 3) {
		t.Error("MayRead(OpRegExpArg A=C+1, A) = false, want true")
	}
	dst[0] = 0
	bytecode.MarkReads(thisCode, 0, dst, 8)
	if dst[0] != (1<<2)|(1<<3) {
		t.Errorf("MarkReads(OpRegExpArg A=C+1) = %#b, want %#b", dst[0], uint64((1<<2)|(1<<3)))
	}
}

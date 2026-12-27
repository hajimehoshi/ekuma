// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package bytecode_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
)

func linearFindHandler(hs []bytecode.Handler, pc int32, closing bool) int {
	for i, h := range hs {
		if pc >= h.Start && pc < h.End && (!closing || h.Finally) {
			return i
		}
	}
	return -1
}

func TestBuildHandlerSpansAndFindHandler(t *testing.T) {
	t.Run("NestedAdjacentAndCatchFinally", func(t *testing.T) {
		var hs []bytecode.Handler
		// 20 disjoint blocks with nested catch + finally pairs (innermost first),
		// wrapped by an outer catch and an outer finally.
		for i := range 20 {
			base := int32(i * 10)
			// Inner catch [base+2, base+5)
			hs = append(hs, bytecode.Handler{
				Start:  base + 2,
				End:    base + 5,
				Target: base + 5,
			})
			// Inner finally [base+2, base+5) (identical range, higher index)
			hs = append(hs, bytecode.Handler{
				Start:   base + 2,
				End:     base + 5,
				Target:  base + 6,
				Finally: true,
			})
			// Block handler [base, base+8)
			hs = append(hs, bytecode.Handler{
				Start:   base,
				End:     base + 8,
				Target:  base + 8,
				Finally: i%2 == 0,
			})
		}
		// Outer catch [0, 200) and outer finally [0, 200).
		hs = append(hs,
			bytecode.Handler{
				Start:  0,
				End:    200,
				Target: 200,
			},
			bytecode.Handler{
				Start:   0,
				End:     200,
				Target:  201,
				Finally: true,
			},
		)

		f := &bytecode.Func{
			Handlers: hs,
		}
		f.BuildHandlerSpans(nil)
		if len(f.HandlerSpans) == 0 {
			t.Fatalf("expected non-empty HandlerSpans for %d handlers", len(hs))
		}
		for pc := int32(-1); pc <= 205; pc++ {
			for _, closing := range []bool{false, true} {
				got := f.FindHandler(pc, closing)
				want := linearFindHandler(hs, pc, closing)
				if got != want {
					t.Errorf("FindHandler(pc=%d, closing=%v) = %d, want %d", pc, closing, got, want)
				}
			}
		}
	})

	t.Run("AllEmptyHandlers", func(t *testing.T) {
		hs := make([]bytecode.Handler, 32)
		for i := range hs {
			hs[i] = bytecode.Handler{
				Start:  int32(i),
				End:    int32(i),
				Target: int32(i),
			}
		}
		f := &bytecode.Func{
			Handlers: hs,
		}
		f.BuildHandlerSpans(nil)
		if len(f.HandlerSpans) == 0 {
			t.Fatalf("expected sentinel HandlerSpans for %d empty handlers", len(hs))
		}
		for pc := range int32(35) {
			if got := f.FindHandler(pc, false); got != -1 {
				t.Errorf("FindHandler(%d, false) = %d, want -1", pc, got)
			}
			if got := f.FindHandler(pc, true); got != -1 {
				t.Errorf("FindHandler(%d, true) = %d, want -1", pc, got)
			}
		}
	})
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestSuspendBitsetWithinBudgetOverflow(t *testing.T) {
	// On 32-bit int, (1<<21)*1024 overflows signed int32 to -2147483648.
	if compiler.SuspendBitsetWithinBudget(1<<21, 0, 65535) {
		t.Error("SuspendBitsetWithinBudget(1<<21, 0, 65535) = true, want false")
	}
	if compiler.SuspendBitsetWithinBudget(1<<20, 1<<20, 65535) {
		t.Error("SuspendBitsetWithinBudget(1<<20, 1<<20, 65535) = true, want false")
	}
	if !compiler.SuspendBitsetWithinBudget(1<<17, 0, 64) {
		t.Error("SuspendBitsetWithinBudget(1<<17, 0, 64) = false, want true")
	}
	if compiler.SuspendBitsetWithinBudget((1<<17)+1, 0, 64) {
		t.Error("SuspendBitsetWithinBudget((1<<17)+1, 0, 64) = true, want false")
	}
}

func TestClearDeadAtSuspensionsBoundedGrowth(t *testing.T) {
	var b strings.Builder
	b.WriteString("function* g() {\n")
	const n = 200
	for i := range n {
		fmt.Fprintf(&b, "let v%d = %d;\n", i, i)
	}
	b.WriteString("let keep = 1;\n")
	for range n {
		b.WriteString("yield keep;\n")
	}
	b.WriteString("return keep;\n}\n")

	prog, err := parser.ParseScript(wtf8.String(b.String()), parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	fn, err := compiler.CompileScript(nil, prog, "bounded.js")
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	if len(fn.Protos) != 1 {
		t.Fatalf("len(fn.Protos) = %d, want 1", len(fn.Protos))
	}
	gen := fn.Protos[0]
	if err := gen.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	// Dead-register clearing at suspensions uses SuspendLiveMask instead of inserting
	// OpLoadUndef instructions before every yield.
	var loadUndefs int
	var yieldCount int
	for pc, in := range gen.Code {
		if in.Op == bytecode.OpLoadUndef {
			loadUndefs++
		}
		if in.Op == bytecode.OpYield {
			yieldCount++
			mask := gen.SuspendLiveMask(pc)
			if mask == nil {
				t.Errorf("yield at pc %d has nil SuspendLiveMask", pc)
				continue
			}
			// Only keep should remain live across each yield; the 200 dead locals must be 0.
			var liveBits int
			for _, w := range mask {
				for x := w; x != 0; x &= x - 1 {
					liveBits++
				}
			}
			if liveBits > 2 {
				t.Errorf("yield at pc %d has %d live bits in SuspendLiveMask, want <= 2", pc, liveBits)
			}
		}
	}
	if yieldCount != n {
		t.Errorf("yield count = %d, want %d", yieldCount, n)
	}
	if loadUndefs > 10 {
		t.Errorf("found %d OpLoadUndef instructions (code len %d), want no per-yield clearing inserts", loadUndefs, len(gen.Code))
	}
}

func TestSuspendLiveMaskWithDynamicScope(t *testing.T) {
	src := `
function* g() {
	if (false) eval("");
	let keep = 1;
	{
		let dead = { big: 1 };
		keep += dead.big;
	}
	yield keep;
	return keep;
}
`
	prog, err := parser.ParseScript(wtf8.String(src), parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	fn, err := compiler.CompileScript(nil, prog, "dynamic-scope.js")
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	gen := fn.Protos[0]
	if err := gen.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(gen.SuspendPCs) < 2 {
		t.Fatalf("len(SuspendPCs) = %d, want >= 2 (OpInitialYield + OpYield)", len(gen.SuspendPCs))
	}
	var checkedYield bool
	for pc, in := range gen.Code {
		if in.Op != bytecode.OpYield {
			continue
		}
		checkedYield = true
		mask := gen.SuspendLiveMask(pc)
		if mask == nil {
			t.Errorf("OpYield at pc %d has nil SuspendLiveMask in dynamic-scope generator", pc)
		}
	}
	if !checkedYield {
		t.Error("expected OpYield in compiled generator")
	}
}

func TestClearDeadAtSuspensionsCloseUpvalsDoesNotExpandCeiling(t *testing.T) {
	src := `
function* g() {
	let a = 1;
	yield a;
	for (let i = 0; i < 1; i++) {
		let b = 2;
		let c = 3;
		let d = 4;
		let f = () => ++d;
		f();
	}
	return a;
}
`
	prog, err := parser.ParseScript(wtf8.String(src), parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	fn, err := compiler.CompileScript(nil, prog, "closeupvals.js")
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	gen := fn.Protos[0]
	if err := gen.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	var yieldC int32 = -1
	var hasCloseUpvals bool
	for _, in := range gen.Code {
		if in.Op == bytecode.OpYield {
			yieldC = in.C
		}
		if in.Op == bytecode.OpCloseUpvals {
			hasCloseUpvals = true
		}
	}
	if !hasCloseUpvals {
		t.Fatal("expected OpCloseUpvals in compiled generator")
	}
	// Only 'a' (register 0) is live across yield; OpCloseUpvals and later block's pinned 'd'
	// must not expand yield's ceiling C past the live register.
	if yieldC < 0 || yieldC > 2 {
		t.Errorf("OpYield ceiling C = %d, want <= 2 (NumRegs=%d)", yieldC, gen.NumRegs)
	}
}

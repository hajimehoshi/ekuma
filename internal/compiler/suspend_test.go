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
	// Without a linear cap, ~200 dead locals * 200 yields would insert ~40,000 OpLoadUndef instructions.
	var loadUndefs int
	for _, in := range gen.Code {
		if in.Op == bytecode.OpLoadUndef {
			loadUndefs++
		}
	}
	if loadUndefs > 2000 {
		t.Errorf("inserted %d OpLoadUndef instructions (code len %d), want bounded linear growth", loadUndefs, len(gen.Code))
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

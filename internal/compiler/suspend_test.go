// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler_test

import (
	"fmt"
	"math"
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
	if compiler.SuspendBitsetWithinBudget(1, 0, math.MaxInt32) {
		t.Error("SuspendBitsetWithinBudget(1, 0, math.MaxInt32) = true, want false")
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

func TestOpenUpvalsPropagateAcrossTryEvalEnv(t *testing.T) {
	// OpEvalEnv captures bindings unconditionally on entry to a nested function with direct eval,
	// so its captured registers must propagate out of try blocks into catch handlers.
	src := `
function* g() {
	let captured = 1;
	try {
		const nested = () => eval("captured");
		throw nested;
	} catch (e) {
		yield e;
	}
}
`
	prog, err := parser.ParseScript(wtf8.String(src), parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	fn, err := compiler.CompileScript(nil, prog, "evalenv-try.js")
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	gen := fn.Protos[0]
	if err := gen.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(gen.EvalEnvs) == 0 || len(gen.EvalEnvs[0].Regs) == 0 {
		t.Fatal("expected EvalEnvs in compiled generator")
	}
	capturedReg := int(gen.EvalEnvs[0].Regs[0])
	var checked bool
	for pc, in := range gen.Code {
		if in.Op != bytecode.OpYield {
			continue
		}
		checked = true
		mask := gen.SuspendLiveMask(pc)
		if mask == nil {
			t.Fatalf("OpYield at pc %d has nil SuspendLiveMask", pc)
		}
		if mask[capturedReg/64]&(1<<uint(capturedReg%64)) == 0 {
			t.Errorf("OpYield at pc %d omitted OpEvalEnv register %d from SuspendLiveMask (mask=%#x)", pc, capturedReg, mask[capturedReg/64])
		}
	}
	if !checked {
		t.Fatal("expected OpYield in compiled generator")
	}
}

func TestSuspendLivenessDirectEvalPrecision(t *testing.T) {
	t.Run("non-capturing sloppy eval does not pin unused params", func(t *testing.T) {
		src := `
function* f(a, b) {
	eval("1");
	yield 0;
	return 1;
}
`
		f := compileF(t, src)
		if f.LazyArgsReg < 0 {
			t.Fatalf("LazyArgsReg = %d, want >= 0", f.LazyArgsReg)
		}
		var checked bool
		for pc, in := range f.Code {
			if in.Op != bytecode.OpYield {
				continue
			}
			checked = true
			mask := f.SuspendLiveMask(pc)
			if mask == nil {
				t.Fatalf("OpYield at pc %d has nil SuspendLiveMask", pc)
			}
			if mask[0]&0b11 != 0 {
				t.Errorf("OpYield at pc %d retained dead params after non-capturing eval (mask=%#x)", pc, mask[0])
			}
			if mask[f.LazyArgsReg/64]&(1<<uint(f.LazyArgsReg%64)) != 0 {
				t.Errorf("OpYield at pc %d retained dead lazy arguments reg %d", pc, f.LazyArgsReg)
			}
			if in.Flags&bytecode.FlagClearExtra == 0 {
				t.Errorf("OpYield at pc %d did not set FlagClearExtra", pc)
			}
		}
		if !checked {
			t.Fatal("expected OpYield")
		}
	})

	t.Run("non-capturing strict eval does not pin unused params or unmapped arguments", func(t *testing.T) {
		src := `
function* f(a) {
	"use strict";
	eval("1");
	yield 0;
	return 1;
}
`
		f := compileF(t, src)
		if f.LazyArgsReg != -1 {
			t.Errorf("LazyArgsReg = %d, want -1", f.LazyArgsReg)
		}
		argsReg := -1
		for _, in := range f.Code {
			if in.Op == bytecode.OpArguments {
				argsReg = int(in.A)
				break
			}
		}
		if argsReg < 0 {
			t.Fatal("expected OpArguments in strict direct-eval generator")
		}
		var checked bool
		for pc, in := range f.Code {
			if in.Op != bytecode.OpYield {
				continue
			}
			checked = true
			mask := f.SuspendLiveMask(pc)
			if mask == nil {
				t.Fatalf("OpYield at pc %d has nil SuspendLiveMask", pc)
			}
			if mask[0]&1 != 0 {
				t.Errorf("OpYield at pc %d retained dead param r0 (mask=%#x)", pc, mask[0])
			}
			if mask[argsReg/64]&(1<<uint(argsReg%64)) != 0 {
				t.Errorf("OpYield at pc %d retained dead unmapped arguments reg %d", pc, argsReg)
			}
		}
		if !checked {
			t.Fatal("expected OpYield")
		}
	})

	t.Run("post-yield eval still retains params and lazy arguments", func(t *testing.T) {
		src := `
function* f(a) {
	yield 0;
	return eval("a + arguments.length");
}
`
		f := compileF(t, src)
		if f.LazyArgsReg < 0 {
			t.Fatalf("LazyArgsReg = %d, want >= 0", f.LazyArgsReg)
		}
		var checked bool
		for pc, in := range f.Code {
			if in.Op != bytecode.OpYield {
				continue
			}
			checked = true
			mask := f.SuspendLiveMask(pc)
			if mask == nil {
				t.Fatalf("OpYield at pc %d has nil SuspendLiveMask", pc)
			}
			if mask[0]&1 == 0 {
				t.Errorf("OpYield at pc %d dropped param r0 before post-yield eval (mask=%#x)", pc, mask[0])
			}
			if mask[f.LazyArgsReg/64]&(1<<uint(f.LazyArgsReg%64)) == 0 {
				t.Errorf("OpYield at pc %d dropped lazy arguments reg %d before post-yield eval", pc, f.LazyArgsReg)
			}
			if in.Flags&bytecode.FlagClearExtra != 0 {
				t.Errorf("OpYield at pc %d prematurely set FlagClearExtra before post-yield eval", pc)
			}
		}
		if !checked {
			t.Fatal("expected OpYield")
		}
	})

	t.Run("mapped arguments skips shadowed duplicate parameter", func(t *testing.T) {
		src := `
function* f(a, a) {
	const args = arguments;
	yield args[0];
	return args[1];
}
`
		f := compileF(t, src)
		var checked bool
		for pc, in := range f.Code {
			if in.Op != bytecode.OpYield {
				continue
			}
			checked = true
			mask := f.SuspendLiveMask(pc)
			if mask == nil {
				t.Fatalf("OpYield at pc %d has nil SuspendLiveMask", pc)
			}
			// r0 is shadowed and never mapped; r1 is mapped.
			if mask[0]&0b01 != 0 {
				t.Errorf("OpYield at pc %d pinned shadowed param r0 (mask=%#x)", pc, mask[0])
			}
			if mask[0]&0b10 == 0 {
				t.Errorf("OpYield at pc %d dropped mapped param r1 (mask=%#x)", pc, mask[0])
			}
		}
		if !checked {
			t.Fatal("expected OpYield")
		}
	})
}

func TestSuspendLivenessKillsIteratorsAndEvalDefs(t *testing.T) {
	// Verify that dead registers from exited blocks, completed for-of/for-in/pair-destructuring
	// loops, and eval destination overwrites are not retained in SuspendLiveMask for both
	// NumRegs <= 64 and NumRegs > 64.
	for _, padRegs := range []int{0, 70} {
		name := fmt.Sprintf("pad%d", padRegs)
		t.Run(name, func(t *testing.T) {
			var b strings.Builder
			b.WriteString("function* g(arr, obj, map) {\n")
			for i := range padRegs {
				fmt.Fprintf(&b, "let p%d = %d;\n", i, i)
			}
			b.WriteString(`
	let sum = 0;
	{
		let dead = { v: 1 };
		sum += dead.v;
	}
	for (const x of arr) { sum += x.v; }
	for (const k in obj) { sum += k.length; }
	for (const [k, v] of map) { sum += k.v + v.v; }
	yield sum;
	let r = eval("1");
	return sum + r;
}
`)
			prog, err := parser.ParseScript(wtf8.String(b.String()), parser.Options{})
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			fn, err := compiler.CompileScript(nil, prog, "liveness.js")
			if err != nil {
				t.Fatalf("CompileScript: %v", err)
			}
			gen := fn.Protos[0]
			if err := gen.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			if padRegs > 64 && gen.NumRegs <= 64 {
				t.Fatalf("expected NumRegs > 64, got %d", gen.NumRegs)
			}
			var checked bool
			for pc, in := range gen.Code {
				if in.Op != bytecode.OpYield {
					continue
				}
				checked = true
				mask := gen.SuspendLiveMask(pc)
				if mask == nil {
					t.Fatalf("OpYield at pc %d has nil SuspendLiveMask", pc)
				}
				// Registers above the emission watermark (such as the exited block and loop
				// temporaries) must not inflate in.C past the live outer variables.
				if int(in.C) > padRegs+10 || int(in.C) >= gen.NumRegs-5 {
					t.Errorf("OpYield ceiling C = %d, want <= %d and < %d (NumRegs=%d)", in.C, padRegs+10, gen.NumRegs-5, gen.NumRegs)
				}
			}
			if !checked {
				t.Fatal("expected OpYield in compiled generator")
			}
		})
	}
}

func TestSuspendLivenessClearsFallthroughDefA(t *testing.T) {
	tests := []struct {
		name      string
		src       string
		checkOp   bytecode.Opcode
		suspendOp bytecode.Opcode
	}{
		{
			name: "for_await_OpIterResultValue",
			src: `
async function f(iter) {
	let out = 0;
	for await (const x of iter) {
		out += x.v;
	}
	return out;
}
`,
			checkOp:   bytecode.OpIterResultValue,
			suspendOp: bytecode.OpAwait,
		},
		{
			name: "yield_star_OpYieldDelegateResult",
			src: `
function* g(iter) {
	let r = yield* iter;
	return r;
}
`,
			checkOp:   bytecode.OpYieldDelegateResult,
			suspendOp: bytecode.OpYield,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.ParseScript(wtf8.String(tc.src), parser.Options{})
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			fn, err := compiler.CompileScript(nil, prog, tc.name+".js")
			if err != nil {
				t.Fatalf("CompileScript: %v", err)
			}
			gen := fn.Protos[0]
			if err := gen.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			defReg := int32(-1)
			checkPC := -1
			for pc, in := range gen.Code {
				if in.Op == tc.checkOp {
					defReg = in.A
					checkPC = pc
					break
				}
			}
			if defReg < 0 {
				t.Fatalf("compiled function missing %s", tc.checkOp)
			}
			// Check the loop suspension preceding checkOp (for await) or inside the delegation
			// loop (yield*), not an unrelated handler await that reuses the same register slot.
			var foundSuspend bool
			for pc, in := range gen.Code {
				if in.Op != tc.suspendOp {
					continue
				}
				if tc.checkOp == bytecode.OpIterResultValue && pc > checkPC {
					continue
				}
				foundSuspend = true
				mask := gen.SuspendLiveMask(pc)
				if mask == nil {
					t.Fatalf("%s at pc %d has nil SuspendLiveMask", tc.suspendOp, pc)
				}
				if mask[defReg/64]&(1<<uint(defReg%64)) != 0 {
					t.Errorf("%s at pc %d keeps fallthrough-defined register r%d (from %s at pc %d) live in SuspendLiveMask", tc.suspendOp, pc, defReg, tc.checkOp, checkPC)
				}
			}
			if !foundSuspend {
				t.Fatalf("compiled function missing %s", tc.suspendOp)
			}
		})
	}
}

func TestSuspendLivenessRestArgsAndDeadParam(t *testing.T) {
	src := `
async function f(a, ...rest) {
	let n = a.v;
	await p;
	return n + rest.length;
}
`
	prog, err := parser.ParseScript(wtf8.String(src), parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	fn, err := compiler.CompileScript(nil, prog, "rest-await.js")
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	gen := fn.Protos[0]
	if err := gen.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	var checked bool
	for pc, in := range gen.Code {
		if in.Op != bytecode.OpAwait {
			continue
		}
		checked = true
		mask := gen.SuspendLiveMask(pc)
		if mask == nil {
			t.Fatalf("OpAwait at pc %d has nil SuspendLiveMask", pc)
		}
		// Parameter a (register 0) is dead across await p.
		if mask[0]&1 != 0 {
			t.Errorf("OpAwait at pc %d kept dead param r0 live (mask=%#x)", pc, mask[0])
		}
		// OpRestArgs already consumed extra arguments before await p, so FlagClearExtra must be set.
		if in.Flags&bytecode.FlagClearExtra == 0 {
			t.Errorf("OpAwait at pc %d did not set FlagClearExtra after OpRestArgs", pc)
		}
	}
	if !checked {
		t.Fatal("expected OpAwait in compiled async function")
	}
}

func TestSuspendLivenessNestedHandlers(t *testing.T) {
	src := `
function* g(keepOuter, deadInner) {
	let outerVal = keepOuter.v;
	try {
		let deadVal = deadInner.v;
		try {
			yield outerVal + deadVal;
		} finally {
			outerVal += 1;
		}
	} finally {
		outerVal += 2;
	}
	return outerVal;
}
`
	prog, err := parser.ParseScript(wtf8.String(src), parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	fn, err := compiler.CompileScript(nil, prog, "nested-handlers.js")
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	gen := fn.Protos[0]
	if err := gen.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	var checked bool
	for pc, in := range gen.Code {
		if in.Op != bytecode.OpYield {
			continue
		}
		checked = true
		mask := gen.SuspendLiveMask(pc)
		if mask == nil {
			t.Fatalf("OpYield at pc %d has nil SuspendLiveMask", pc)
		}
		// Both parameters (r0, r1) are already consumed into outerVal/deadVal before yield.
		if mask[0]&0b11 != 0 {
			t.Errorf("OpYield at pc %d kept consumed params live across nested try/finally (mask=%#x)", pc, mask[0])
		}
	}
	if !checked {
		t.Fatal("expected OpYield in compiled generator")
	}
}

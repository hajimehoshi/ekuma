// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

type budgetPoller struct {
	polls     int
	pollLimit int
	allocs    int64
	allocCap  int64
}

var errBudgetStop = new(struct{})

func (p *budgetPoller) Poll() {
	p.polls++
	if p.pollLimit > 0 && p.polls >= p.pollLimit {
		panic(errBudgetStop)
	}
}

func (p *budgetPoller) ChargeAlloc(n int) {
	p.allocs += int64(n)
	if p.allocCap > 0 && p.allocs >= p.allocCap {
		panic(errBudgetStop)
	}
}

func catchBudgetStop(fn func()) (stopped bool) {
	defer func() {
		if r := recover(); r != nil {
			if r != errBudgetStop {
				panic(r)
			}
			stopped = true
		}
	}()
	fn()
	return false
}

func TestConstPoolAndKeyPolling(t *testing.T) {
	const largeLen = 2*poll.Interval + 17
	strA := wtf8.String(strings.Repeat("a", largeLen-1) + "1")
	strB := wtf8.String(strings.Repeat("a", largeLen-1) + "2")

	bigA := bytes.Repeat([]byte{0x5a}, largeLen)
	bigB := bytes.Repeat([]byte{0x5a}, largeLen)
	bigB[largeLen-1] = 0x5b

	for _, tc := range []struct {
		name    string
		preload int
	}{
		{
			name:    "scanned",
			preload: 0,
		},
		{
			name:    "mapped",
			preload: compiler.MaxScanned + 4,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bp := &budgetPoller{}
			p := compiler.NewConstPoolWithPollerForTest(bp)
			defer p.Release()
			for i := range tc.preload {
				p.ConstNum(float64(i + 1))
				p.Key(wtf8.String(fmt.Sprintf("k%d", i)))
			}

			iStrA := p.ConstStr(strA)
			if got := p.ConstStr(strA); got != iStrA {
				t.Errorf("large string did not deduplicate: got %d, want %d", got, iStrA)
			}
			iStrB := p.ConstStr(strB)
			if iStrB == iStrA {
				t.Errorf("distinct large strings collided at %d", iStrA)
			}
			if bp.polls == 0 {
				t.Errorf("large string constant pool operations did not poll")
			}

			pollsBeforeBig := bp.polls
			iBigA := p.ConstBigInt(bigA)
			if got := p.ConstBigInt(bigA); got != iBigA {
				t.Errorf("large BigInt did not deduplicate: got %d, want %d", got, iBigA)
			}
			iBigB := p.ConstBigInt(bigB)
			if iBigB == iBigA {
				t.Errorf("distinct large BigInts collided at %d", iBigA)
			}
			if bp.polls <= pollsBeforeBig {
				t.Errorf("large BigInt constant pool operations did not poll")
			}

			pollsBeforeKey := bp.polls
			iKeyA := p.Key(strA)
			if got := p.Key(strA); got != iKeyA {
				t.Errorf("large key did not deduplicate: got %d, want %d", got, iKeyA)
			}
			iKeyB := p.Key(strB)
			if iKeyB == iKeyA {
				t.Errorf("distinct large keys collided at %d", iKeyA)
			}
			if bp.polls <= pollsBeforeKey {
				t.Errorf("large key lookup/insert did not poll")
			}

			bf := p.Finish()
			if len(bf.Consts) == 0 || len(bf.Keys) == 0 {
				t.Errorf("unexpected empty Consts (%d) or Keys (%d)", len(bf.Consts), len(bf.Keys))
			}

			// Verify cancellation fires during large constant/key hashing.
			cancelBP := &budgetPoller{
				pollLimit: 2,
			}
			cp := compiler.NewConstPoolWithPollerForTest(cancelBP)
			defer cp.Release()
			stopped := catchBudgetStop(func() {
				for i := range tc.preload {
					cp.ConstNum(float64(i + 1))
				}
				cp.ConstStr(strA)
				cp.ConstStr(strA)
				cp.ConstBigInt(bigA)
				cp.ConstBigInt(bigA)
				cp.Key(strA)
				cp.Key(strA)
			})
			if !stopped {
				t.Errorf("expected cancellation during large constant/key pool operations")
			}
		})
	}
}

func TestDeepNestedLabelsPolling(t *testing.T) {
	const depth = 40
	longPrefix := strings.Repeat("L", poll.Interval+32)
	var b strings.Builder
	for i := range depth {
		fmt.Fprintf(&b, "%s_%d: while (true) {\n", longPrefix, i)
	}
	fmt.Fprintf(&b, "break %s_0;\n", longPrefix)
	for range depth {
		b.WriteString("}\n")
	}

	prog, err := parser.ParseScript(wtf8.String(b.String()), parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript failed: %v", err)
	}

	bp := &budgetPoller{}
	if _, err := compiler.CompileScript(bp, prog, "labels.js"); err != nil {
		t.Fatalf("CompileScript failed: %v", err)
	}
	if bp.polls == 0 {
		t.Errorf("deeply nested long-label lookup did not poll")
	}

	cancelBP := &budgetPoller{
		pollLimit: 2,
	}
	stopped := catchBudgetStop(func() {
		_, _ = compiler.CompileScript(cancelBP, prog, "labels.js")
	})
	if !stopped {
		t.Errorf("expected cancellation during deeply nested label compilation")
	}
}

func TestDeepDynamicScopeDynDepth(t *testing.T) {
	// Nested with statements and functions verifying O(1) dynDepth matches exact dynamic scope count.
	src := `
function outer(a) {
	with (o1) {
		let b = 1;
		with (o2) {
			function inner() {
				with (o3) {
					return a + b + unresolved;
				}
			}
			return inner;
		}
	}
}
`
	prog, err := parser.ParseScript(wtf8.String(src), parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript failed: %v", err)
	}
	bf, err := compiler.CompileScript(nil, prog, "dyn.js")
	if err != nil {
		t.Fatalf("CompileScript failed: %v", err)
	}
	if len(bf.Protos) != 1 || len(bf.Protos[0].Protos) != 1 {
		t.Fatalf("unexpected proto hierarchy: outer=%d", len(bf.Protos))
	}
	inner := bf.Protos[0].Protos[0]

	got := map[string]int32{}
	for _, in := range inner.Code {
		if in.Op == bytecode.OpResolveName {
			got[string(inner.Keys[in.B])] = in.C
		}
	}
	want := map[string]int32{
		"a":          3, // o3 (inner) + o2 + o1 (outer)
		"b":          2, // o3 (inner) + o2 (outer)
		"unresolved": 3, // o3 + o2 + o1
	}
	for name, wantDepth := range want {
		if got[name] != wantDepth {
			t.Errorf("OpResolveName depth for %q: got %d, want %d", name, got[name], wantDepth)
		}
	}
}

func TestCompilerAllocAndLongIdentPolling(t *testing.T) {
	var b strings.Builder
	b.WriteString("function f(")
	const nParams = 400
	for i := range nParams {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "p%d", i)
	}
	b.WriteString(") { return {")
	longKey := strings.Repeat("k", poll.Interval+16)
	for i := range 25 {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%s_%d: p%d", longKey, i, i)
	}
	b.WriteString("}; }")

	prog, err := parser.ParseScript(wtf8.String(b.String()), parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript failed: %v", err)
	}

	bp := &budgetPoller{}
	if _, err := compiler.CompileScript(bp, prog, "alloc.js"); err != nil {
		t.Fatalf("CompileScript failed: %v", err)
	}
	if bp.polls == 0 {
		t.Errorf("expected polls during compilation of long identifiers and many parameters")
	}
	if bp.allocs == 0 {
		t.Errorf("expected allocation charges during compilation")
	}

	cancelBP := &budgetPoller{
		allocCap: 4096,
	}
	stopped := catchBudgetStop(func() {
		_, _ = compiler.CompileScript(cancelBP, prog, "alloc.js")
	})
	if !stopped {
		t.Errorf("expected allocation budget cancellation during compilation")
	}
}

func TestSealLoopLongIdentPolling(t *testing.T) {
	longA := strings.Repeat("a", poll.Interval+17)
	longB := strings.Repeat("b", poll.Interval+17)
	src := fmt.Sprintf("function f(n) { let %s = 'x'; let %s = 'y'; for (let i = 0; i < n; i++) { %s = %s + 'z'; %s += 'w'; } return %s + %s; }",
		longA, longB, longA, longA, longB, longA, longB)
	prog, err := parser.ParseScript(wtf8.String(src), parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript failed: %v", err)
	}
	bp := &budgetPoller{}
	if _, err := compiler.CompileScript(bp, prog, "sealloop.js"); err != nil {
		t.Fatalf("CompileScript failed: %v", err)
	}
	if bp.polls == 0 {
		t.Error("expected polls during sealLoop with long variable names")
	}
}

func TestStraightLinePollCheckpoints(t *testing.T) {
	countCheckpoints := func(f *bytecode.Func) int {
		var n int
		for pc, instr := range f.Code {
			if instr.Op == bytecode.OpJump && int(instr.A) == pc+1 {
				n++
			}
		}
		return n
	}

	repeatJoin := func(s, sep string, n int) string {
		var b strings.Builder
		b.Grow((len(s) + len(sep)) * n)
		for i := range n {
			if i > 0 {
				b.WriteString(sep)
			}
			b.WriteString(s)
		}
		return b.String()
	}

	var varDecls strings.Builder
	varDecls.WriteString("function f() { var ")
	for i := range 5000 {
		if i > 0 {
			varDecls.WriteByte(',')
		}
		fmt.Fprintf(&varDecls, "v%d = %d", i, i)
	}
	varDecls.WriteString("; return v0; }")

	var switchCases strings.Builder
	switchCases.WriteString("function f(x) { switch (x) { ")
	for i := range 5000 {
		fmt.Fprintf(&switchCases, "case %d: ", i)
	}
	switchCases.WriteString("return 1; } return 0; }")

	// Dead-branch backward jumps (if (false) continue;) every ~2500 instructions
	// must not suppress straight-line poll checkpoints on the fallthrough path.
	var deadBranch strings.Builder
	deadBranch.WriteString("function f(x, cond) { while (cond) { ")
	for range 4 {
		deadBranch.WriteString(strings.Repeat("x = x + 1; ", 1500))
		deadBranch.WriteString("if (false) continue; ")
	}
	deadBranch.WriteString("break; } return x; }")

	testCases := []struct {
		name string
		src  string
	}{
		{
			name: "SequenceExprValue",
			src:  "function f(x) { return (" + repeatJoin("x++", ",", 5000) + "); }",
		},
		{
			name: "SequenceExprEffect",
			src:  "function f(x) { (" + repeatJoin("x++", ",", 5000) + "); return x; }",
		},
		{
			name: "BinaryChain",
			src:  "function f(x) { return " + repeatJoin("x.a", "+", 2500) + "; }",
		},
		{
			name: "LogicalValue",
			src:  "function f(x) { return " + repeatJoin("x.a", "&&", 2500) + "; }",
		},
		{
			name: "LogicalCond",
			src:  "function f(x) { if (" + repeatJoin("x.a", "&&", 2500) + ") return 1; return 0; }",
		},
		{
			name: "CondExpr",
			src:  "function f(x) { return " + strings.Repeat("x ? 1 : ", 2500) + "0; }",
		},
		{
			name: "VarDecl",
			src:  varDecls.String(),
		},
		{
			name: "SwitchCases",
			src:  switchCases.String(),
		},
		{
			name: "MemberChain",
			src:  "function f(o, x) { return o" + strings.Repeat("[x + 1]", 2500) + "; }",
		},
		{
			name: "DeadBranchBackwardJump",
			src:  deadBranch.String(),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.ParseScript(wtf8.String(tc.src), parser.Options{})
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			s, err := compiler.CompileScript(nil, prog, tc.name+".js")
			if err != nil {
				t.Fatalf("CompileScript: %v", err)
			}
			f := findFunc(s, "f")
			if f == nil {
				t.Fatal("function f not found")
			}
			if len(f.Code) < 4096 {
				t.Fatalf("code length = %d, want >= 4096 to exercise straight-line checkpoints", len(f.Code))
			}
			if got := countCheckpoints(f); got == 0 {
				t.Errorf("%s: emitted 0 straight-line poll checkpoints across %d instructions", tc.name, len(f.Code))
			}
		})
	}
}

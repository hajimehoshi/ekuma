// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler_test

import (
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestClobberAnalysisNestedChain(t *testing.T) {
	depth := 2900
	links := 128000
	if runtime.GOARCH == "wasm" {
		depth = 200
		links = 2000
	}
	var b strings.Builder
	b.WriteString("function f(x) { return ")
	for range depth {
		b.WriteString("x-(")
	}
	b.WriteString("0")
	for range links {
		b.WriteString("+1")
	}
	for range depth {
		b.WriteByte(')')
	}
	b.WriteString("; }")

	prog, err := parser.ParseScript(wtf8.String(b.String()), parser.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var polls int
	if _, err := compiler.CompileScript(poll.Func(func() {
		polls++
	}), prog, "nested.js"); err != nil {
		t.Fatal(err)
	}
	if polls == 0 && runtime.GOARCH != "wasm" {
		t.Error("expected poll callback to be invoked during compilation")
	}
}

func TestLeftSkewedChainsConstantRegs(t *testing.T) {
	links := 130000
	if runtime.GOARCH == "wasm" {
		links = 2500
	}

	t.Run("BinarySub", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("function f(a, b) { return (a|0)")
		for range links {
			b.WriteString("-b")
		}
		b.WriteString("; }")
		f := compileF(t, b.String())
		if f.NumRegs > 16 {
			t.Errorf("NumRegs = %d, want <= 16", f.NumRegs)
		}
	})

	t.Run("MemberChain", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("function f(a) { return a")
		for range links {
			b.WriteString(".b")
		}
		b.WriteString("; }")
		f := compileF(t, b.String())
		if f.NumRegs > 16 {
			t.Errorf("NumRegs = %d, want <= 16", f.NumRegs)
		}
	})

	t.Run("LogicalLoop", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("function f(a) { while (a")
		for range links {
			b.WriteString("&&a")
		}
		b.WriteString(") break; return a")
		for range 1000 {
			b.WriteString("||a")
		}
		b.WriteString("; }")
		f := compileF(t, b.String())
		if f.NumRegs > 16 {
			t.Errorf("NumRegs = %d, want <= 16", f.NumRegs)
		}
	})

	t.Run("CallChain", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("function f(a) { return a")
		for range links {
			b.WriteString("()")
		}
		b.WriteString("; }")
		f := compileF(t, b.String())
		if f.NumRegs > 16 {
			t.Errorf("NumRegs = %d, want <= 16", f.NumRegs)
		}
	})

	t.Run("MethodCallChain", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("function f(a) { return a")
		for range links / 2 {
			b.WriteString(".b()")
		}
		b.WriteString("; }")
		f := compileF(t, b.String())
		if f.NumRegs > 16 {
			t.Errorf("NumRegs = %d, want <= 16", f.NumRegs)
		}
	})

	t.Run("TaggedTemplateChain", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("function f(a) { return a")
		for range links {
			b.WriteString("`x`")
		}
		b.WriteString("; }")
		f := compileF(t, b.String())
		if f.NumRegs > 16 {
			t.Errorf("NumRegs = %d, want <= 16", f.NumRegs)
		}
	})

	t.Run("BinaryAddStringValued", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("function f(a) { let s = a")
		for range links {
			b.WriteString("+a")
		}
		b.WriteString(`+""; return s; }`)
		f := compileF(t, b.String())
		if f.NumRegs > 16 {
			t.Errorf("NumRegs = %d, want <= 16", f.NumRegs)
		}
	})

	t.Run("LogicalNonStringValued", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("function f() { let x = 1")
		for range links {
			b.WriteString("&&1")
		}
		b.WriteString("; return x; }")
		f := compileF(t, b.String())
		if f.NumRegs > 16 {
			t.Errorf("NumRegs = %d, want <= 16", f.NumRegs)
		}
	})

	t.Run("EvalsUnconditionally", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("let u = 1; function f(a) { while (a")
		for range links {
			b.WriteString("+a")
		}
		b.WriteString("+u) break; }")
		f := compileF(t, b.String())
		if f.NumRegs > 16 {
			t.Errorf("NumRegs = %d, want <= 16", f.NumRegs)
		}
	})

	t.Run("ConditionalChain", func(t *testing.T) {
		condLinks := 50000
		if runtime.GOARCH == "wasm" {
			condLinks = 2500
		}
		var b strings.Builder
		b.WriteString("function f(a, b) { return ")
		for range condLinks {
			b.WriteString("a?b:")
		}
		b.WriteString("b; }")
		f := compileF(t, b.String())
		if f.NumRegs > 16 {
			t.Errorf("NumRegs = %d, want <= 16", f.NumRegs)
		}
	})
}

func TestWalkBinaryLogicalChainsPoll(t *testing.T) {
	chains := 1
	links := 32768
	if runtime.GOARCH == "wasm" {
		chains = 16
		links = 2048
	}
	for _, tc := range []struct {
		name string
		op   string
	}{
		{
			name: "Binary",
			op:   "+a",
		},
		{
			name: "Logical",
			op:   "&&a",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			b.WriteString("function f(a) { var x;")
			for range chains {
				b.WriteString(" x = a")
				for range links {
					b.WriteString(tc.op)
				}
				b.WriteByte(';')
			}
			b.WriteString(" return x; }")

			prog, err := parser.ParseScript(wtf8.String(b.String()), parser.Options{})
			if err != nil {
				t.Fatal(err)
			}
			type cancelSentinel struct{}
			var polls int
			var cancelled bool
			func() {
				defer func() {
					if r := recover(); r != nil {
						if _, ok := r.(cancelSentinel); ok {
							cancelled = true
							return
						}
						panic(r)
					}
				}()
				_, _ = compiler.CompileScript(poll.Func(func() {
					polls++
					if polls >= 2 {
						panic(cancelSentinel{})
					}
				}), prog, "chain.js")
			}()
			if !cancelled {
				t.Errorf("compilation of %d %d-link %s chain(s) did not cancel via poll (polls=%d)", chains, links, tc.name, polls)
			}
		})
	}
}

func TestStrictConditionalTailCallChainPolls(t *testing.T) {
	links := 50000
	if limits.SmallAddressSpace {
		links = 2500
	}
	for _, tc := range []struct {
		name   string
		prefix string
		suffix string
	}{
		{
			name:   "ReturnStmt",
			prefix: `"use strict"; function f(a, g) { return `,
			suffix: `g(); }`,
		},
		{
			name:   "ArrowExprBody",
			prefix: `"use strict"; const f = (a, g) => `,
			suffix: `g();`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			b.WriteString(tc.prefix)
			for range links {
				b.WriteString("a?g():")
			}
			b.WriteString(tc.suffix)

			prog, err := parser.ParseScript(wtf8.String(b.String()), parser.Options{})
			if err != nil {
				t.Fatal(err)
			}
			var polls int
			var maxGap time.Duration
			last := time.Now()
			if _, err := compiler.CompileScript(poll.Func(func() {
				now := time.Now()
				if gap := now.Sub(last); gap > maxGap {
					maxGap = gap
				}
				last = now
				polls++
			}), prog, "tailchain.js"); err != nil {
				t.Fatal(err)
			}
			if gap := time.Since(last); gap > maxGap {
				maxGap = gap
			}
			if polls == 0 && !limits.SmallAddressSpace {
				t.Errorf("expected poll callback to be invoked during compilation of %d-branch strict conditional chain", links)
			}
			if !limits.SmallAddressSpace && maxGap > 500*time.Millisecond {
				t.Errorf("unpolled compilation gap = %v, want <= 500ms (polls=%d)", maxGap, polls)
			}
		})
	}
}

type debtCountingPoller struct {
	polls     int
	limit     int
	allocDebt int
	onLimit   func()
}

func (p *debtCountingPoller) Poll() {
	p.allocDebt = 0
	p.polls++
	if p.limit > 0 && p.polls >= p.limit && p.onLimit != nil {
		p.onLimit()
	}
}

func (p *debtCountingPoller) ChargeAlloc(bytes int) {
	if bytes <= 0 {
		return
	}
	if bytes >= poll.Interval-p.allocDebt {
		p.Poll()
		return
	}
	p.allocDebt += bytes
}

func TestModuleRequestAttributesScalingAndPoll(t *testing.T) {
	n := 400
	if limits.SmallAddressSpace {
		n = 150
	}
	build := func(count int) string {
		var b strings.Builder
		// Duplicate requests with reordered attributes and a distinct phase to verify deduplication.
		b.WriteString(`import "m" with { b: "2", a: "1" };` + "\n")
		b.WriteString(`import "m" with { a: "1", b: "2" };` + "\n")
		b.WriteString(`import defer * as d from "m";` + "\n")
		for i := range count {
			b.WriteString(`import "m" with { a: "`)
			b.WriteString(strconv.Itoa(i))
			b.WriteString(`", b: "v", c: "w", d: "x" };` + "\n")
		}
		return b.String()
	}

	compileCount := func(count int) (int, int) {
		prog, err := parser.ParseModule(wtf8.String(build(count)), parser.Options{})
		if err != nil {
			t.Fatalf("ParseModule(count=%d): %v", count, err)
		}
		var poller debtCountingPoller
		_, mod, err := compiler.CompileModule(&poller, prog, "mod.mjs")
		if err != nil {
			t.Fatalf("CompileModule(count=%d): %v", count, err)
		}
		return len(mod.Requests), poller.polls
	}

	reqsN, pollsN := compileCount(n)
	if want := n + 2; reqsN != want {
		t.Errorf("Requests(n=%d) = %d, want %d", n, reqsN, want)
	}
	reqs4N, polls4N := compileCount(4 * n)
	if want := 4*n + 2; reqs4N != want {
		t.Errorf("Requests(4n=%d) = %d, want %d", 4*n, reqs4N, want)
	}
	if pollsN >= 2 {
		ratio := float64(polls4N) / float64(pollsN)
		if ratio > 7 {
			t.Errorf("module request poll scaling ratio polls(%d)/polls(%d) = %d/%d = %.2f, want <= 7", 4*n, n, polls4N, pollsN, ratio)
		}
	}

	// Verify cancellation during attribute allocation/sorting/hashing on a single import with many attributes.
	var wide strings.Builder
	wide.WriteString(`import "m" with { `)
	attrCount := poll.AllocLimit[bytecode.ImportAttribute]() + 1
	for i := range attrCount {
		if i > 0 {
			wide.WriteString(", ")
		}
		wide.WriteString("k")
		wide.WriteString(strconv.Itoa(attrCount - i))
		wide.WriteString(`: "v"`)
	}
	wide.WriteString(" };")
	prog, err := parser.ParseModule(wtf8.String(wide.String()), parser.Options{})
	if err != nil {
		t.Fatalf("ParseModule(wide): %v", err)
	}
	type cancelSentinel struct{}
	var cancelled bool
	poller := debtCountingPoller{
		limit: 1,
		onLimit: func() {
			panic(cancelSentinel{})
		},
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(cancelSentinel); ok {
					cancelled = true
					return
				}
				panic(r)
			}
		}()
		_, _, _ = compiler.CompileModule(&poller, prog, "wide.mjs")
	}()
	if !cancelled {
		t.Errorf("wide import attributes compilation did not cancel via poll (polls=%d)", poller.polls)
	}
}

func TestIsParamScalingAndArrayPatternElisionPoll(t *testing.T) {
	t.Run("IsParamCaching", func(t *testing.T) {
		n := 400
		if limits.SmallAddressSpace {
			n = 150
		}
		compileParams := func(count int) int {
			var b strings.Builder
			b.WriteString("function f(")
			for i := range count {
				if i > 0 {
					b.WriteByte(',')
				}
				b.WriteByte('p')
				b.WriteString(strconv.Itoa(i))
			}
			b.WriteString(") { let s = ''; for (let i = 0; i < 1; i++) { ")
			for i := range count {
				b.WriteString("s += p")
				b.WriteString(strconv.Itoa(i))
				b.WriteString("; ")
			}
			b.WriteString("} return s; }")
			prog, err := parser.ParseScript(wtf8.String(b.String()), parser.Options{})
			if err != nil {
				t.Fatalf("ParseScript(count=%d): %v", count, err)
			}
			var poller debtCountingPoller
			if _, err := compiler.CompileScript(&poller, prog, "params.js"); err != nil {
				t.Fatalf("CompileScript(count=%d): %v", count, err)
			}
			return poller.polls
		}
		pollsN := compileParams(n)
		polls4N := compileParams(4 * n)
		if pollsN >= 2 {
			ratio := float64(polls4N) / float64(pollsN)
			if ratio > 7 {
				t.Errorf("isParam poll scaling ratio polls(%d)/polls(%d) = %d/%d = %.2f, want <= 7", 4*n, n, polls4N, pollsN, ratio)
			}
		}
	})

	t.Run("ArrayPatternElisionPoll", func(t *testing.T) {
		elisions := poll.Interval + 4096
		src := "function f([" + strings.Repeat(",", elisions) + "x]) { return x; }"
		prog, err := parser.ParseScript(wtf8.String(src), parser.Options{})
		if err != nil {
			t.Fatalf("ParseScript: %v", err)
		}
		type cancelSentinel struct{}
		var cancelled bool
		poller := debtCountingPoller{
			limit: 1,
			onLimit: func() {
				panic(cancelSentinel{})
			},
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(cancelSentinel); ok {
						cancelled = true
						return
					}
					panic(r)
				}
			}()
			_, _ = compiler.CompileScript(&poller, prog, "elision.js")
		}()
		if !cancelled {
			t.Errorf("ArrayPattern with %d elisions did not cancel via poll (polls=%d)", elisions, poller.polls)
		}
	})
}

func TestDisjointBlockAppendBindingsScaling(t *testing.T) {
	n := 400
	if limits.SmallAddressSpace {
		n = 150
	}
	compileBlocks := func(count int) int {
		var b strings.Builder
		b.WriteString("function f() {\n")
		// Include a non-string write in the first block to exercise appendRefused preservation.
		b.WriteString("{ let s = ''; for (let i = 0; i < 2; i++) { s = 1; s += 2; } }\n")
		for range count {
			b.WriteString("{ let s = ''; for (let i = 0; i < 2; i++) s += 'a'; for (let i = 0; i < 2; i++) s.length; }\n")
		}
		b.WriteString("}")
		prog, err := parser.ParseScript(wtf8.String(b.String()), parser.Options{})
		if err != nil {
			t.Fatalf("ParseScript(count=%d): %v", count, err)
		}
		var poller debtCountingPoller
		if _, err := compiler.CompileScript(&poller, prog, "blocks.js"); err != nil {
			t.Fatalf("CompileScript(count=%d): %v", count, err)
		}
		return poller.polls
	}

	pollsN := compileBlocks(n)
	polls4N := compileBlocks(4 * n)
	if pollsN >= 2 {
		ratio := float64(polls4N) / float64(pollsN)
		if ratio > 7 {
			t.Errorf("disjoint block appendBindings poll scaling ratio polls(%d)/polls(%d) = %d/%d = %.2f, want <= 7", 4*n, n, polls4N, pollsN, ratio)
		}
	}
}

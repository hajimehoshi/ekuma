// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func compileWithPollCount(t *testing.T, src string, file string) (*bytecode.Func, int) {
	t.Helper()
	prog, err := parser.ParseScript(wtf8.String(src), parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript(%s): %v", file, err)
	}
	var polls int
	fn, err := compiler.CompileScript(poll.Func(func() {
		polls++
	}), prog, file)
	if err != nil {
		t.Fatalf("CompileScript(%s): %v", file, err)
	}
	return fn, polls
}

func runCompiledNumber(t *testing.T, fn *bytecode.Func) float64 {
	t.Helper()
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	v, _, err := cx.NewScript(fn).ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	return cx.ToNumber(v)
}

func TestBinaryChainManyLocalsLinear(t *testing.T) {
	const n = 3000
	var sb strings.Builder
	sb.WriteString("function f(x) {\n")
	for i := range n {
		fmt.Fprintf(&sb, "  let v%d = x + %d + 1;\n", i, i)
	}
	sb.WriteString("  return v0 + v")
	fmt.Fprintf(&sb, "%d;\n}\nf(10);\n", n-1)

	fn, polls := compileWithPollCount(t, sb.String(), "binarychain_linear.js")
	// Linear compilation of 3000 bindings and binary chains stays well under 40 polls;
	// an O(N^2) scope scan in isTempReg takes >500 polls.
	if polls > 40 {
		t.Errorf("CompileScript polls = %d, want <= 40", polls)
	}
	got := runCompiledNumber(t, fn)
	want := float64((10 + 0 + 1) + (10 + (n - 1) + 1))
	if got != want {
		t.Errorf("f(10) = %v, want %v", got, want)
	}
}

func TestAnonymousClassEvalHiddenSortedBindsLinear(t *testing.T) {
	const n = 3000
	var sb strings.Builder
	sb.WriteString("const k = 'f';\nconst C = class {\n")
	for i := range n {
		fmt.Fprintf(&sb, "  [k + %d] = () => eval('%d');\n", i, i)
	}
	sb.WriteString("};\nconst inst = new C();\ninst.f0() + inst.f")
	fmt.Fprintf(&sb, "%d();\n", n-1)

	fn, polls := compileWithPollCount(t, sb.String(), "class_sortedbinds_linear.js")
	// Linear compilation caches the empty eval-visible sortedBinds result;
	// rescanning all N evalHidden bindings per field initializer takes >500 polls.
	if polls > 80 {
		t.Errorf("CompileScript polls = %d, want <= 80", polls)
	}
	var walk func(*bytecode.Func)
	walk = func(f *bytecode.Func) {
		for _, es := range f.EvalScopes {
			for node := es.Bindings; node != nil; node = node.Parent {
				for _, v := range node.Vars {
					if strings.HasPrefix(v.Name, "%fieldkey") {
						t.Errorf("EvalBindings captured hidden binding %q", v.Name)
					}
				}
			}
		}
		for _, p := range f.Protos {
			walk(p)
		}
	}
	walk(fn)

	got := runCompiledNumber(t, fn)
	want := float64(n - 1)
	if got != want {
		t.Errorf("inst.f0() + inst.f%d() = %v, want %v", n-1, got, want)
	}
}

func TestDuplicateSimpleParamsUnbindLinear(t *testing.T) {
	const n = 3000
	var sb strings.Builder
	sb.WriteString("function f(")
	for i := range n {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, "p%d", i)
	}
	for i := range n {
		fmt.Fprintf(&sb, ",p%d", i)
	}
	fmt.Fprintf(&sb, ") {\n  return p0 + p%d;\n}\n", n-1)
	sb.WriteString("f(")
	for i := range 2 * n {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, "%d", i)
	}
	sb.WriteString(");\n")

	fn, polls := compileWithPollCount(t, sb.String(), "dup_params_linear.js")
	// Linear unbind via swap-with-last stays well under 40 polls;
	// linear scanning and deleting from scope.binds takes >500 polls.
	if polls > 40 {
		t.Errorf("CompileScript polls = %d, want <= 40", polls)
	}
	if len(fn.Protos) == 0 {
		t.Fatal("expected function prototype for f")
	}
	proto := fn.Protos[0]
	if proto.NumParams != 2*n {
		t.Errorf("NumParams = %d, want %d", proto.NumParams, 2*n)
	}
	if len(proto.ShadowedParams) != 2*n {
		t.Errorf("len(ShadowedParams) = %d, want %d", len(proto.ShadowedParams), 2*n)
	} else {
		for i := range n {
			if !proto.ShadowedParams[i] {
				t.Errorf("ShadowedParams[%d] = false, want true", i)
				break
			}
		}
		for i := n; i < 2*n; i++ {
			if proto.ShadowedParams[i] {
				t.Errorf("ShadowedParams[%d] = true, want false", i)
				break
			}
		}
	}
	got := runCompiledNumber(t, fn)
	want := float64(n + (2*n - 1))
	if got != want {
		t.Errorf("f(...) = %v, want %v", got, want)
	}
}

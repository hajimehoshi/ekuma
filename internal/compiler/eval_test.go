// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestCompileEvalEnvDepthLimit(t *testing.T) {
	prog, err := parser.ParseScript("x", parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	const limit = 1 << 20
	var head *bytecode.EvalBindings
	for range limit + 1 {
		head = &bytecode.EvalBindings{
			Parent:  head,
			EnvLink: true,
		}
	}
	scope := &bytecode.EvalScope{
		Bindings: head,
	}
	_, err = compiler.CompileEval(nil, prog, "<eval>", scope)
	if _, ok := errors.AsType[*compiler.Error](err); !ok {
		t.Errorf("CompileEval error = %v, want *compiler.Error", err)
	}
}

func TestCompileEvalConcurrentSharedBindings(t *testing.T) {
	// Script with nested scopes so EvalScope.Bindings has a shared EnvLink parent chain.
	scriptProg, err := parser.ParseScript(`
		function outer() {
			let alpha = 1;
			function inner() {
				let beta = 2;
				return eval("alpha + beta");
			}
			return inner();
		}
	`, parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	scriptFn, err := compiler.CompileScript(nil, scriptProg, "shared.js")
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	var chainedScope *bytecode.EvalScope
	var findEvalScope func(*bytecode.Func)
	findEvalScope = func(f *bytecode.Func) {
		if chainedScope != nil {
			return
		}
		if len(f.EvalScopes) > 0 {
			chainedScope = &f.EvalScopes[0]
			return
		}
		for _, p := range f.Protos {
			findEvalScope(p)
		}
	}
	findEvalScope(scriptFn)
	if chainedScope == nil || chainedScope.Bindings == nil {
		t.Fatal("failed to locate compiled EvalScope with Bindings")
	}

	// Flat EvalScope (Bindings == nil) with shared Vars slice.
	flatScope := &bytecode.EvalScope{
		Vars: []bytecode.EvalVar{
			{
				Name:  "alpha",
				Kind:  bytecode.EvalVarLet,
				Index: 0,
				Local: true,
			},
		},
	}

	evalProg, err := parser.ParseScript(`
		(function () {
			let gamma = 3;
			return eval("alpha + gamma");
		})()
	`, parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript(eval): %v", err)
	}

	for _, tc := range []struct {
		name  string
		scope *bytecode.EvalScope
	}{
		{
			name:  "ChainedBindings",
			scope: chainedScope,
		},
		{
			name:  "FlatVars",
			scope: flatScope,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var wg sync.WaitGroup
			for range 8 {
				wg.Go(func() {
					for range 16 {
						if _, err := compiler.CompileEval(nil, evalProg, "<eval>", tc.scope); err != nil {
							t.Errorf("CompileEval: %v", err)
							return
						}
					}
				})
			}
			wg.Wait()
		})
	}
}

func TestClassFieldKeyExcludedFromDirectEval(t *testing.T) {
	prog, err := parser.ParseScript(`
		let k = "dyn";
		class C {
			[eval("'m'")]() { return eval("1"); }
			constructor() { eval("2"); }
			[k] = () => 3;
		}
	`, parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	fn, err := compiler.CompileScript(nil, prog, "class-eval.js")
	if err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	var walk func(*bytecode.Func)
	walk = func(f *bytecode.Func) {
		for _, es := range f.EvalScopes {
			for _, v := range es.Vars {
				if strings.HasPrefix(v.Name, "%fieldkey") {
					t.Errorf("EvalScope.Vars captured %q", v.Name)
				}
			}
			for node := es.Bindings; node != nil; node = node.Parent {
				for _, v := range node.Vars {
					if strings.HasPrefix(v.Name, "%fieldkey") {
						t.Errorf("EvalBindings captured %q", v.Name)
					}
				}
			}
		}
		for _, p := range f.Protos {
			walk(p)
		}
	}
	walk(fn)
}

func TestSortedBindsLongNamesPoll(t *testing.T) {
	prefix := strings.Repeat("a", poll.Interval+16)
	var sb strings.Builder
	sb.WriteString("function f() {\n")
	for i := range 8 {
		sb.WriteString("let ")
		sb.WriteString(prefix)
		sb.WriteByte(byte('h' - i))
		sb.WriteString(" = 0;\n")
	}
	sb.WriteString("eval('');\n}\n")

	prog, err := parser.ParseScript(wtf8.String(sb.String()), parser.Options{})
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}

	var polls int
	if _, err := compiler.CompileScript(poll.Func(func() {
		polls++
	}), prog, "long-binds.js"); err != nil {
		t.Fatalf("CompileScript: %v", err)
	}
	if polls == 0 {
		t.Error("CompileScript did not poll while sorting long binding names")
	}

	type stopSignal struct{}
	var cancelled bool
	func() {
		defer func() {
			if r := recover(); r == (stopSignal{}) {
				cancelled = true
			} else if r != nil {
				panic(r)
			}
		}()
		_, _ = compiler.CompileScript(poll.Func(func() {
			panic(stopSignal{})
		}), prog, "long-binds.js")
	}()
	if !cancelled {
		t.Error("CompileScript did not cancel when poller panicked during sortedBinds")
	}
}

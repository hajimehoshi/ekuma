// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma"
	"github.com/hajimehoshi/ekuma/internal/limits"
)

// TestDirectEvalLinearTime checks that compiling many functions or blocks containing direct
// eval in a scope with many bindings scales linearly rather than quadratically.
func TestDirectEvalLinearTime(t *testing.T) {
	const src = `
		function buildFuncForm(n) {
			let s = "";
			for (let i = 0; i < n; i++) s += "let a" + i + "=" + i + ";";
			for (let i = 0; i < n; i++) s += "function f" + i + "(){return eval('a" + i + "');}";
			s += "return f0() + f" + (n - 1) + "();";
			return new Function(s);
		}
		function buildBlockForm(n) {
			let s = "let sum = 0;";
			for (let i = 0; i < n; i++) s += "let a" + i + "=" + i + ";";
			for (let i = 0; i < n; i++) s += "{let b=" + i + ";if(b===0||b===" + (n - 1) + ")sum+=eval('a'+b+'+b');}";
			s += "return sum;";
			return new Function(s);
		}
		var fn1 = buildFuncForm(2500);
		if (fn1() !== 2499) throw new Error("func form");
		var fn2 = buildBlockForm(5000);
		if (fn2() !== 9998) throw new Error("block form");
		"ok";
	`
	var vm ekuma.VM
	ctx, cancel := context.WithTimeout(t.Context(), linearTimeDeadline())
	defer cancel()
	v, err := runScript(ctx, &vm, "direct-eval-linear", src)
	if err != nil {
		t.Fatalf("runScript: %v", err)
	}
	if got := v.String(); got != "ok" {
		t.Errorf("got %q, want %q", got, "ok")
	}
}

// TestDirectEvalDeepEnvChainUpvalResolution checks that direct eval resolving many outer
// upvalues across a deep evalEnv chain scales as O(depth + upvals) and honors cancellation.
func TestDirectEvalDeepEnvChainUpvalResolution(t *testing.T) {
	const numVars = 400
	var decls strings.Builder
	var sumExpr strings.Builder
	for i := range numVars {
		decls.WriteString("let v")
		decls.WriteString(itoaForTest(i))
		decls.WriteString(" = 1;\n")
		if i > 0 {
			sumExpr.WriteString(" + ")
		}
		sumExpr.WriteString("v")
		sumExpr.WriteString(itoaForTest(i))
	}
	src := decls.String() + `
		const blockDepth = 50;
		const rounds = 40;
		const stepSrc = "{ let b = 0; ".repeat(blockDepth) + "(function(s) { return eval(s); })" + " }".repeat(blockDepth);
		let fn = function(s) { return eval(s); };
		for (let i = 0; i < rounds; i++) {
			fn = fn(stepSrc);
		}
		fn(` + "`" + sumExpr.String() + "`" + `);
	`
	var vm ekuma.VM
	ctx, cancel := context.WithTimeout(t.Context(), linearTimeDeadline())
	defer cancel()
	v, err := runScript(ctx, &vm, "direct-eval-deep-upvals", src)
	if err != nil {
		t.Fatalf("runScript: %v", err)
	}
	if got := v.Int(); got != numVars {
		t.Errorf("got %d, want %d", got, numVars)
	}
}

// TestDeepBindInstanceOfCancelPoisonsVM checks that cancelling during a deep bound-function
// instanceof walk stops execution and permanently poisons the VM even inside try/catch.
func TestDeepBindInstanceOfCancelPoisonsVM(t *testing.T) {
	n := limits.MaxEngineNatives + 200
	setup := `
		var f = function() {};
		for (var i = 0; i < ` + itoaForTest(n) + `; i++) {
			f = f.bind(null);
		}
		var caught = false;
	`
	const loop = `
		for (var j = 0; j < 100000; j++) {
			try {
				({}) instanceof f;
			} catch (e) {
				caught = true;
			}
		}
	`
	var vm ekuma.VM
	if _, err := runScript(t.Context(), &vm, "setup", setup); err != nil {
		t.Fatalf("setup: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err := runScript(ctx, &vm, "loop", loop)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
	// The VM must be permanently poisoned after cancellation.
	var panicked bool
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		_, _ = runScript(t.Context(), &vm, "after", "1 + 1")
	}()
	if !panicked {
		t.Errorf("expected VM to be poisoned after cancellation")
	}
}

func itoaForTest(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

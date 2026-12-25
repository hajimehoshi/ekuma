// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"testing"

	"github.com/hajimehoshi/ekuma"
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

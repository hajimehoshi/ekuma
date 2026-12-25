// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package ekuma_test

import (
	"context"
	"testing"

	"github.com/hajimehoshi/ekuma"
)

// TestSparseArrayMovesLinearTime checks that moving elements of a sparse array with a dense
// index 0 scales near-linearly across shift, unshift, splice, and copyWithin.
func TestSparseArrayMovesLinearTime(t *testing.T) {
	const src = `
		function makeSparse() {
			var a = [];
			for (var i = 0; i < 16000; i++) a[i * 1000] = i + 1;
			return a;
		}
		var a = makeSparse();
		if (a.shift() !== 1 || a[999] !== 2 || a[15998999] !== 16000) throw new Error("shift");
		var b = makeSparse();
		if (b.unshift(0) !== 15999002 || b[0] !== 0 || b[1] !== 1 || b[1001] !== 2) throw new Error("unshift");
		var c = makeSparse();
		if (c.splice(0, 1)[0] !== 1 || c[999] !== 2) throw new Error("splice");
		var d = makeSparse();
		d.copyWithin(0, 1);
		if (0 in d || d[999] !== 2 || d[15998999] !== 16000) throw new Error("copyWithin");
		"ok";
	`
	var vm ekuma.VM
	ctx, cancel := context.WithTimeout(t.Context(), linearTimeDeadline())
	defer cancel()
	v, err := runScript(ctx, &vm, "sparse-moves", src)
	if err != nil {
		t.Fatalf("runScript: %v", err)
	}
	if got := v.String(); got != "ok" {
		t.Errorf("got %q, want %q", got, "ok")
	}
}

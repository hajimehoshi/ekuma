// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/compiler"
	"github.com/hajimehoshi/ekuma/internal/parser"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func countOpCaptureScopes(f *bytecode.Func) int {
	n := 0
	for _, in := range f.Code {
		if in.Op == bytecode.OpCaptureScopes {
			n++
		}
	}
	for _, p := range f.Protos {
		n += countOpCaptureScopes(p)
	}
	return n
}

func TestCaptureScopesElision(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want int
	}{
		{
			name: "default class constructor inside with",
			src:  `with (o) { class C {} }`,
			want: 0,
		},
		{
			name: "closure without dynamic scope access inside with",
			src:  `with (o) { const f = (a, b) => a + b; }`,
			want: 0,
		},
		{
			name: "closure with own local arguments inside with",
			src:  `with (o) { function f() { return arguments[0]; } }`,
			want: 0,
		},
		{
			name: "closure inside sloppy eval without free identifiers",
			src:  `function f() { eval(""); return (a) => a + 1; }`,
			want: 0,
		},
		{
			name: "closure reading free identifier inside with",
			src:  `with (o) { const f = () => x; }`,
			want: 1,
		},
		{
			name: "nested closure calling direct eval inside with",
			src:  `with (o) { function f() { return function g() { return eval("x"); }; } }`,
			want: 2,
		},
		{
			name: "inner with scope does not force outer capture",
			src:  `with (outer) { function f(inner) { var x = 1; with (inner) { return () => x; } } }`,
			want: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.ParseScript(wtf8.String(tc.src), parser.Options{})
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			f, err := compiler.CompileScript(nil, prog, "test.js")
			if err != nil {
				t.Fatalf("CompileScript: %v", err)
			}
			if got := countOpCaptureScopes(f); got != tc.want {
				t.Errorf("OpCaptureScopes count = %d, want %d", got, tc.want)
			}
		})
	}
}

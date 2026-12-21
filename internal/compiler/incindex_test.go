// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/bytecode"
)

// TestIncGetIndex tests that an increment right before an index read with its result as the key
// becomes an OpIncGetIndex or an OpPostIncGetIndex.
func TestIncGetIndex(t *testing.T) {
	testCases := []struct {
		name string

		// src is a function f.
		src string

		op    bytecode.Opcode
		count int
	}{
		{
			name:  "prefix",
			src:   `function f(a, i) { return a[++i]; }`,
			op:    bytecode.OpIncGetIndex,
			count: 1,
		},
		{
			name:  "postfix",
			src:   `function f(a, i) { return a[i++]; }`,
			op:    bytecode.OpPostIncGetIndex,
			count: 1,
		},
		{
			name:  "method callee",
			src:   `function f(a, i) { return a[i++](); }`,
			op:    bytecode.OpPostIncGetIndex,
			count: 1,
		},
		{
			name:  "increment of another variable",
			src:   `function f(a, i, j) { ++i; return a[j] + i; }`,
			op:    bytecode.OpIncGetIndex,
			count: 0,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := compileF(t, tc.src)
			count := 0
			for pc, i := range f.Code {
				if i.Op != bytecode.OpIncGetIndex && i.Op != bytecode.OpPostIncGetIndex {
					continue
				}
				if i.Op == tc.op {
					count++
				} else {
					t.Errorf("instruction at %d: got %s, want %s", pc, i.Op, tc.op)
				}
			}
			if count != tc.count {
				t.Errorf("%s instructions: got %d, want %d", tc.op, count, tc.count)
			}
		})
	}
}

func TestPostIncGetIndexEmission(t *testing.T) {
	testCases := []struct {
		name   string
		src    string
		wantOp bytecode.Opcode
	}{
		{
			name:   "read index temp",
			src:    `function f(a, i) { return a[i++]; }`,
			wantOp: bytecode.OpPostIncGetIndex,
		},
		{
			name:   "read index shift temp",
			src:    `function f(a, i) { return a[i++] >> 14; }`,
			wantOp: bytecode.OpPostIncGetIndex,
		},
		{
			name:   "method callee temp",
			src:    `function f(a, i) { return a[i++](); }`,
			wantOp: bytecode.OpPostIncGetIndex,
		},
		{
			name:   "read index assigned to local stays OpPostInc",
			src:    `function f(a, i) { let x; const v = a[x = i++]; return v + x; }`,
			wantOp: bytecode.OpPostInc,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := compileF(t, tc.src)
			found := false
			for _, in := range f.Code {
				if in.Op == tc.wantOp {
					found = true
				}
			}
			if !found {
				t.Fatalf("did not emit %s", tc.wantOp)
			}
		})
	}
}

func TestIncGetIndexAddUnroll(t *testing.T) {
	f := compileF(t, `function f(a, x, lastX, i, j, k) {
		return a * (lastX + x[++i] + x[++j] + x[++k]);
	}`)
	var incAdds, unrolls int
	for _, in := range f.Code {
		if in.Op == bytecode.OpIncGetIndexAdd {
			incAdds++
			if in.Flags&bytecode.FlagUnrollIncGetIndex != 0 {
				unrolls++
			}
		}
	}
	if incAdds != 3 {
		t.Errorf("OpIncGetIndexAdd count = %d, want 3", incAdds)
	}
	if unrolls != 1 {
		t.Errorf("FlagUnrollIncGetIndex count = %d, want 1", unrolls)
	}
}

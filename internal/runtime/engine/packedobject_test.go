// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

// TestPackedNumsPlainObject checks the element storage of plain objects. The values that these
// objects hold are checked in testdata/scripts/builtins/objects-with-many-numbers-at-indices.js.
func TestPackedNumsPlainObject(t *testing.T) {
	const prelude = `
		function fill(o, n) {
			for (let i = 0; i < n; i++) o[i] = i;
			return o;
		}
		function change(f) {
			const o = fill({ label: "x" }, 20);
			f(o);
			return o;
		}
	`
	tests := []struct {
		name string
		src  string
		want bool
	}{
		{
			name: "before the first growth",
			src:  `fill({ label: "x" }, 12)`,
			want: false,
		},
		{
			name: "after the first growth",
			src:  `fill({ label: "x" }, 20)`,
			want: true,
		},
		{
			name: "many elements",
			src:  `fill({ label: "x" }, 200)`,
			want: true,
		},
		{
			name: "named properties and elements added after packing",
			src:  `change(o => { o.a = 1; o.b = 2; o.c = 3; o.d = 4; o.e = 5; o[0] = 100.5; o[20] = 200; })`,
			want: true,
		},
		{
			name: "literal",
			src: `({
				0: 10, 1: 11, 2: 12, 3: 13, 4: 14, 5: 15, 6: 16, 7: 17,
				8: 18, 9: 19, 10: 20, 11: 21, 12: 22, 13: 23, 14: 24, 15: 25,
				16: 26, 17: 27, 0: 99, tag: "ok",
			})`,
			want: true,
		},
		{
			name: "clone",
			src:  `({ ...fill({ label: "x" }, 21) })`,
			want: true,
		},
		{
			name: "store far past the end",
			src:  `change(o => { o[1000] = 42; })`,
			want: false,
		},
		{
			name: "store that leaves a gap",
			src:  `change(o => { o[23] = 99; })`,
			want: false,
		},
		{
			name: "string stored to an element",
			src:  `change(o => { o[5] = "five"; })`,
			want: false,
		},
		{
			name: "object appended",
			src:  `change(o => { o[20] = {}; })`,
			want: false,
		},
		{
			name: "deleted element",
			src:  `change(o => { delete o[7]; })`,
			want: false,
		},
		{
			name: "custom prototype",
			src:  `fill(Object.create({}), 20)`,
			want: false,
		},
		{
			name: "element on Object.prototype",
			src: `(() => {
				Object.defineProperty(Object.prototype, "20", {
					configurable: true,
					value: 888,
				});
				try {
					return fill({}, 20);
				} finally {
					delete Object.prototype[20];
				}
			})()`,
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			v, err := runScript(cx, "packed_obj", prelude+tc.src)
			if err != nil {
				t.Fatal(err)
			}
			raw := heap.ObjectRaw(v.Object())
			if got := raw.IsPacked(); got != tc.want {
				t.Errorf("IsPacked() = %t, want %t", got, tc.want)
			}
			if got := raw.IsPackedNums(); got != tc.want {
				t.Errorf("IsPackedNums() = %t, want %t", got, tc.want)
			}
			if raw.IsPackedInts() {
				t.Error("IsPackedInts() = true, want false")
			}
		})
	}
}

func TestIncrementIndexReadsUnroll(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "unroll", `
		(function(obj, i0, i1, i2, s) {
			s += obj[++i0];
			s += obj[++i1];
			s += obj[++i2];
			return [s, i0, i1, i2, obj.tag];
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	fn := heap.ObjectFn(v.Object())
	found, aliased, unroll := hasUnrollableIncGetIndex(fn.Code().Code())
	if !found || aliased || !unroll {
		t.Errorf("unroll = (found=%t, aliased=%t, unroll=%t), want (true, false, true)", found, aliased, unroll)
	}
}

func TestBackwardFilledArrayStaysBoxed(t *testing.T) {
	cx := newTestContext(t)
	v, err := runScript(cx, "backward", `
		const a = new Array();
		for (let k = 25; k >= 0; --k) {
			a[k] = (k << 14) | (k + 7);
		}
		a;
	`)
	if err != nil {
		t.Fatal(err)
	}
	if heap.ObjectRaw(v.Object()).IsPacked() {
		t.Error("IsPacked() = true, want false")
	}
}

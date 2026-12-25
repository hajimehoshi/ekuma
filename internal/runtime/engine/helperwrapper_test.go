// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func evalHelperTestScript(t *testing.T, cx *engine.ExecutionContext, name, src string) heap.Value {
	t.Helper()
	u, err := engine.ParseUnboundScript(nil, cx.UnicodeVersion(), name, src)
	if err != nil {
		t.Fatalf("compile %s: %v", name, err)
	}
	v, _, err := cx.BindScript(u).ScriptEvaluation()
	if err != nil {
		t.Fatalf("eval %s: %v", name, err)
	}
	return v
}

func TestSimpleNewWrapper(t *testing.T) {
	cx := newDiffContext(t)
	v := evalHelperTestScript(t, cx, "simple_new_wrapper.js", `
		function Pair(car, cdr) {
			this.car = car;
			this.cdr = cdr;
		}
		var count = 0;
		({
			cons(car, cdr) { return new Pair(car, cdr); },
			swapCons(a, b) { return new Pair(b, a); },
			emptyPair() { return new Pair(); },
			countingCons(a, b) {
				count++;
				return new Pair(a, b);
			},
		});
	`)
	cx.Run(func() {
		for _, tc := range []struct {
			name string
			want bool
		}{
			{
				name: "cons",
				want: true,
			},
			{
				name: "swapCons",
				want: true,
			},
			{
				name: "emptyPair",
				want: true,
			},
			{
				name: "countingCons",
				want: false,
			},
		} {
			fn := heap.ObjectFn(cx.Get(v.Object(), heap.NamedKey(cx.Intern(wtf8.String(tc.name)))).Object()).Code()
			fn.Prepare()
			if got := fn.SimpleNewWrapper() != nil; got != tc.want {
				t.Errorf("%s: SimpleNewWrapper() != nil is %t, want %t", tc.name, got, tc.want)
			}
		}
	})
}

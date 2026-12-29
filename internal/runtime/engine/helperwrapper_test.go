// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"fmt"
	"strings"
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

func TestSimpleNewWrapperGlobalLexRealloc(t *testing.T) {
	cx := newTestContext(t)
	evalHelperTestScript(t, cx, "script1.js", `
		function makeTarget(x) {
			return new Target(x);
		}
	`)
	cx.Run(func() {
		fn := heap.ObjectFn(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("makeTarget")).Object()).Code()
		fn.Prepare()
		if fn.SimpleNewWrapper() == nil {
			t.Fatal("makeTarget: expected SimpleNewWrapper() != nil")
		}
	})

	evalHelperTestScript(t, cx, "script2.js", `
		let Target = function OldCtor(x) {
			this.kind = "OLD";
			this.x = x;
		};
		const warm1 = makeTarget(1);
		if (warm1.kind !== "OLD" || warm1.x !== 1) {
			throw new Error("warm1 failed: " + warm1.kind + "," + warm1.x);
		}
		const warm2 = makeTarget(2);
		if (warm2.kind !== "OLD" || warm2.x !== 2) {
			throw new Error("warm2 failed: " + warm2.kind + "," + warm2.x);
		}
	`)

	var script3 strings.Builder
	for i := range 64 {
		fmt.Fprintf(&script3, "let g%d = %d;\n", i, i)
	}
	script3.WriteString(`
		Target = function NewCtor(x) {
			this.kind = "NEW";
			this.x = x;
		};
		const after1 = makeTarget(42);
		if (after1.kind !== "NEW" || after1.x !== 42) {
			throw new Error("first call after realloc got " + after1.kind + "," + after1.x);
		}
		const after2 = makeTarget(43);
		if (after2.kind !== "NEW" || after2.x !== 43) {
			throw new Error("warmed call after realloc got " + after2.kind + "," + after2.x);
		}
	`)
	evalHelperTestScript(t, cx, "script3.js", script3.String())
}

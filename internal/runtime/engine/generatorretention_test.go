// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"runtime"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func waitForWeakNil(t *testing.T, wp weak.Pointer[heap.Object], label string) {
	t.Helper()
	for range 20 {
		runtime.GC()
		if wp.Value() == nil {
			return
		}
	}
	t.Errorf("%s was still retained after GC", label)
}

func TestSuspendedGeneratorReleasesDeadTemps(t *testing.T) {
	cx := newTestContext(t)
	var tracked weak.Pointer[heap.Object]
	cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
		if len(args) > 0 && args[0].IsObject() {
			tracked = weak.Make(args[0].Object())
		}
		return args[0]
	}), heap.FlagsData)

	evalHelperTestScript(t, cx, "gen.js", `
		function consume(a, b, c) { return 42; }
		function* gen() {
			let n = consume(track({ big: 1 }), { b: 2 }, { c: 3 });
			yield n;
			return n + 1;
		}
		var g = gen();
		var first = g.next();
		if (first.value !== 42 || first.done) throw new Error("unexpected first yield");
	`)

	waitForWeakNil(t, tracked, "temporary argument object across yield")

	evalHelperTestScript(t, cx, "gen2.js", `
		var second = g.next();
		if (second.value !== 43 || !second.done) throw new Error("unexpected return");
	`)
}

func TestSuspendedAsyncReleasesDeadTemps(t *testing.T) {
	cx := newTestContext(t)
	var tracked weak.Pointer[heap.Object]
	cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
		if len(args) > 0 && args[0].IsObject() {
			tracked = weak.Make(args[0].Object())
		}
		return args[0]
	}), heap.FlagsData)

	evalHelperTestScript(t, cx, "async.js", `
		function consume(a, b, c) { return 7; }
		var resolveP;
		var pending = new Promise(r => { resolveP = r; });
		async function run() {
			let n = consume(track({ big: 1 }), { b: 2 }, { c: 3 });
			let v = await pending;
			return n + v;
		}
		var out = run();
	`)

	waitForWeakNil(t, tracked, "temporary argument object across await")

	evalHelperTestScript(t, cx, "async2.js", `
		var result = 0;
		out.then(v => { result = v; });
		resolveP(5);
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "async3.js", `
		if (result !== 12) throw new Error("unexpected async result: " + result);
	`)
}

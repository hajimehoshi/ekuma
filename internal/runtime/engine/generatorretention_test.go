// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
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

func TestResumeAsyncFunctionClearsOnUnwind(t *testing.T) {
	cx := newTestContext(t)
	cause := errors.New("stop")
	var trackedThis weak.Pointer[heap.Object]
	cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
		if len(args) > 0 && args[0].IsObject() {
			trackedThis = weak.Make(args[0].Object())
		}
		return args[0]
	}), heap.FlagsData)
	cx.Define(cx.GlobalObject().Object(), cx.Intern("cancelNow"), cx.NewFunction("cancelNow", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		cx.Interrupt(cause)
		return heap.Undefined
	}), heap.FlagsData)

	_, err := runScript(cx, "async_unwind.js", `
		var resolveP;
		var pending = new Promise(r => { resolveP = r; });
		async function run() {
			await pending;
			return {
				get then() {
					cancelNow();
					for (;;) {}
				}
			};
		}
		var out = run.call(track({ marker: 1 }));
		resolveP(1);
	`)
	if err == nil {
		_, err = cx.RunJobs()
	}
	if !errors.Is(err, cause) {
		t.Fatalf("err = %v, want %v", err, cause)
	}
	waitForWeakNil(t, trackedThis, "async function receiver after underFrameWith unwind")
}

func defineTrackAll(cx *engine.ExecutionContext, tracked *[]weak.Pointer[heap.Object]) {
	cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
		if len(args) > 0 && args[0].IsObject() {
			*tracked = append(*tracked, weak.Make(args[0].Object()))
		}
		return args[0]
	}), heap.FlagsData)
}

func waitForAllWeakNil(t *testing.T, wps []weak.Pointer[heap.Object], label string) {
	t.Helper()
	if len(wps) == 0 {
		t.Fatalf("%s: no objects were tracked", label)
	}
	for i, wp := range wps {
		waitForWeakNil(t, wp, label)
		if wp.Value() != nil {
			t.Errorf("%s[%d] was still retained after GC", label, i)
		}
	}
}

func TestSuspendedGeneratorReleasesDeadLocalsBelowLive(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "gen-dead-local.js", `
		function use(x) { return x.val; }
		function* gen() {
			let dead = track({ val: 10 });
			let keep = use(dead);
			let captured = 5;
			let readCaptured = () => captured;
			yield keep;
			return keep + readCaptured();
		}
		var g = gen();
		var first = g.next();
		if (first.value !== 10 || first.done) throw new Error("unexpected first yield");
	`)

	waitForAllWeakNil(t, tracked, "dead local below live register across yield")

	evalHelperTestScript(t, cx, "gen-dead-local2.js", `
		var second = g.next();
		if (second.value !== 15 || !second.done) throw new Error("unexpected return");
	`)
}

func TestSuspendedAsyncReleasesDeadAwaitedOperandBelowLive(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "async-dead-awaited.js", `
		var resolveThenable;
		function makeThenable() {
			return track({
				then(resolve) {
					resolveThenable = resolve;
				}
			});
		}
		async function run() {
			let p = makeThenable();
			let keep = 30;
			let v = await p;
			return keep + v;
		}
		var out = run();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}

	waitForAllWeakNil(t, tracked, "dead awaited thenable below live register")

	evalHelperTestScript(t, cx, "async-dead-awaited2.js", `
		var result = 0;
		out.then(v => { result = v; });
		resolveThenable(12);
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "async-dead-awaited3.js", `
		if (result !== 42) throw new Error("unexpected async result: " + result);
	`)
}

func TestSuspendedYieldDelegateReleasesDeadState(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "yield-star.js", `
		function makeIterable() {
			let step = 0;
			return track({
				[Symbol.iterator]() {
					return {
						next() {
							step++;
							if (step === 1) return track({ value: 11, done: false });
							return { value: 22, done: true };
						}
					};
				}
			});
		}
		function* gen() {
			let keep = 100;
			let r = yield* makeIterable();
			return keep + r;
		}
		var g = gen();
		var first = g.next();
		if (first.value !== 11 || first.done) throw new Error("unexpected yield* value");
		first = null;
	`)

	waitForAllWeakNil(t, tracked, "yield* iterable and yielded result object")

	evalHelperTestScript(t, cx, "yield-star2.js", `
		var second = g.next();
		if (second.value !== 122 || !second.done) throw new Error("unexpected yield* return");
	`)
}

func TestSuspendedForAwaitOfReleasesDeadState(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "for-await.js", `
		var resolveSecond;
		function makeAsyncIterable() {
			let i = 0;
			return track({
				[Symbol.asyncIterator]() {
					return {
						next() {
							i++;
							if (i === 1) return Promise.resolve({ value: track({ n: 7 }), done: false });
							return new Promise(r => { resolveSecond = r; });
						}
					};
				}
			});
		}
		async function sum() {
			let total = 0;
			var item;
			for await (item of makeAsyncIterable()) {
				total += item.n;
				item = null;
			}
			return total;
		}
		var out = sum();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}

	waitForAllWeakNil(t, tracked, "for-await-of iterable and previous iteration value")

	evalHelperTestScript(t, cx, "for-await2.js", `
		var result = 0;
		out.then(v => { result = v; });
		resolveSecond({ value: undefined, done: true });
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "for-await3.js", `
		if (result !== 7) throw new Error("unexpected for-await result: " + result);
	`)
}

func TestSuspendedAwaitUsingReleasesDeadState(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "await-using.js", `
		var resolveDispose;
		async function run() {
			let keep = 9;
			{
				await using res = track({
					[Symbol.asyncDispose]() {
						return new Promise(r => { resolveDispose = r; });
					}
				});
				let dead = track({ payload: 1 });
				keep += dead.payload;
			}
			return keep;
		}
		var out = run();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}

	waitForAllWeakNil(t, tracked, "await using dead local and disposed resource")

	evalHelperTestScript(t, cx, "await-using2.js", `
		var result = 0;
		out.then(v => { result = v; });
		resolveDispose();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "await-using3.js", `
		if (result !== 10) throw new Error("unexpected await using result: " + result);
	`)
}

func TestInitialYieldAndRestReleasesDeadParams(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "initial-yield.js", `
		function consume(a) { return 3; }
		function* gen(unused, def = consume(track({ d: 1 })), { x } = track({ x: 4 })) {
			yield def + x;
		}
		var g = gen(track({ u: 1 }));
	`)

	waitForAllWeakNil(t, tracked, "dead params and default temps at OpInitialYield")

	evalHelperTestScript(t, cx, "initial-yield2.js", `
		var r = g.next();
		if (r.value !== 7 || r.done) throw new Error("unexpected initial yield result");
	`)

	tracked = nil
	evalHelperTestScript(t, cx, "rest-args.js", `
		function* withRest(...rest) {
			let n = rest.length;
			yield n;
			return n + 1;
		}
		var gr = withRest(track({ a: 1 }), track({ b: 2 }));
		var r1 = gr.next();
		if (r1.value !== 2 || r1.done) throw new Error("unexpected rest yield");
	`)

	waitForAllWeakNil(t, tracked, "extra rest arguments while generator suspended")

	evalHelperTestScript(t, cx, "rest-args2.js", `
		var r2 = gr.next();
		if (r2.value !== 3 || !r2.done) throw new Error("unexpected rest return");
	`)
}

func TestSuspendedGeneratorWithCloseUpvalsReleasesDeadTemps(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "gen-closeupvals.js", `
		function use(x) { return x.v; }
		function* gen() {
			let keep = 1;
			{
				let captured = 2;
				let fn = () => captured;
				let dead = track({ v: 10 });
				keep += use(dead);
				yield keep;
				keep += fn();
			}
			return keep;
		}
		var g = gen();
		var first = g.next();
		if (first.value !== 11 || first.done) throw new Error("unexpected first yield");
	`)

	waitForAllWeakNil(t, tracked, "dead local before OpCloseUpvals across yield")

	evalHelperTestScript(t, cx, "gen-closeupvals2.js", `
		var second = g.next();
		if (second.value !== 13 || !second.done) throw new Error("unexpected return");
	`)
}

func TestSuspendedGeneratorReleasesExtraArgs(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	// 1. OpArguments without rest releases gen.extra when arguments is dead across yield.
	evalHelperTestScript(t, cx, "extra-opargs.js", `
		function* genOpArgs(a) {
			let n = arguments.length;
			let copy = arguments;
			n += copy.length;
			yield n;
			return a;
		}
		var g1 = genOpArgs(1, track({ big: 1 }), track({ big: 2 }));
		if (g1.next().value !== 6) throw new Error("unexpected OpArguments yield");
	`)
	waitForAllWeakNil(t, tracked, "extra args after OpArguments")
	evalHelperTestScript(t, cx, "extra-opargs2.js", `
		if (g1.next().value !== 1) throw new Error("unexpected OpArguments return");
	`)

	// 2. Non-materialized OpApplyFwd releases gen.extra once dead at yield.
	tracked = nil
	evalHelperTestScript(t, cx, "extra-applyfwd.js", `
		function ignore() { return 5; }
		function* genApplyFwd(a) {
			let n = ignore.apply(null, arguments);
			yield n;
			return a;
		}
		var g2 = genApplyFwd(2, track({ big: 3 }), track({ big: 4 }));
		if (g2.next().value !== 5) throw new Error("unexpected OpApplyFwd yield");
	`)
	waitForAllWeakNil(t, tracked, "extra args after non-materialized OpApplyFwd")
	evalHelperTestScript(t, cx, "extra-applyfwd2.js", `
		if (g2.next().value !== 2) throw new Error("unexpected OpApplyFwd return");
	`)

	// 3. Materialized forwardedArguments releases gen.extra once arguments is dead across yield.
	tracked = nil
	evalHelperTestScript(t, cx, "extra-fwdmat.js", `
		const custom = { apply(t, args) { return args.length; } };
		function* genFwdMat(a) {
			let n = custom.apply(null, arguments);
			yield n;
			return a;
		}
		var g3 = genFwdMat(3, track({ big: 5 }), track({ big: 6 }));
		if (g3.next().value !== 3) throw new Error("unexpected materialized OpApplyFwd yield");
	`)
	waitForAllWeakNil(t, tracked, "extra args after materialized forwardedArguments")
	evalHelperTestScript(t, cx, "extra-fwdmat2.js", `
		if (g3.next().value !== 3) throw new Error("unexpected materialized OpApplyFwd return");
	`)
}

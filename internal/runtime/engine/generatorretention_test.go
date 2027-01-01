// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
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

	// 4. Direct eval in a non-strict generator where arguments was already overwritten
	// still releases gen.extra while preserving the overwritten arguments binding.
	tracked = nil
	evalHelperTestScript(t, cx, "extra-eval-overwritten.js", `
		function* genEvalAssign(a) {
			arguments = 42;
			let seen = eval("arguments");
			yield seen;
			return a;
		}
		var g4 = genEvalAssign(4, track({ big: 7 }), track({ big: 8 }));
		if (g4.next().value !== 42) throw new Error("unexpected eval overwritten arguments yield");
	`)
	waitForAllWeakNil(t, tracked, "extra args after direct eval with overwritten arguments")
	evalHelperTestScript(t, cx, "extra-eval-overwritten2.js", `
		if (g4.next().value !== 4) throw new Error("unexpected eval overwritten arguments return");
	`)

	// 5. Direct eval in a non-strict generator where an Annex B block function overwrote
	// arguments before eval still releases gen.extra and sees the block function.
	tracked = nil
	evalHelperTestScript(t, cx, "extra-eval-annexb.js", `
		function* genEvalAnnexB(a) {
			{
				function arguments() { return 99; }
			}
			let seen = eval("arguments()");
			yield seen;
			return a;
		}
		var g5 = genEvalAnnexB(5, track({ big: 9 }), track({ big: 10 }));
		if (g5.next().value !== 99) throw new Error("unexpected eval Annex B arguments yield");
	`)
	waitForAllWeakNil(t, tracked, "extra args after direct eval with Annex B overwritten arguments")
	evalHelperTestScript(t, cx, "extra-eval-annexb2.js", `
		if (g5.next().value !== 5) throw new Error("unexpected eval Annex B arguments return");
	`)

	// 6. Non-strict generator with lazy arguments overwritten before yield and a post-yield
	// direct eval releases gen.extra at suspension without needing eval to reference arguments.
	tracked = nil
	evalHelperTestScript(t, cx, "extra-eval-post-yield-overwritten.js", `
		function* genEvalPostYieldOverwritten(a) {
			arguments = 1;
			yield a;
			let x = eval("2");
			return x + eval("arguments");
		}
		var g6 = genEvalPostYieldOverwritten(6, track({ big: 11 }), track({ big: 12 }));
		if (g6.next().value !== 6) throw new Error("unexpected post-yield overwritten arguments yield");
	`)
	waitForAllWeakNil(t, tracked, "extra args when lazy arguments overwritten before yield with post-yield eval")
	evalHelperTestScript(t, cx, "extra-eval-post-yield-overwritten2.js", `
		if (g6.next().value !== 3) throw new Error("unexpected post-yield overwritten arguments return");
	`)

	// 7. Non-strict generator with lazy arguments not overwritten before yield still preserves
	// extra args for a post-yield direct eval that reads arguments.
	evalHelperTestScript(t, cx, "extra-eval-post-yield-live.js", `
		function* genEvalPostYieldLive(a) {
			yield a;
			return eval("arguments[1]");
		}
		var g7 = genEvalPostYieldLive(7, 77);
		if (g7.next().value !== 7) throw new Error("unexpected post-yield live arguments yield");
		if (g7.next().value !== 77) throw new Error("unexpected post-yield live arguments return");
	`)

	// 8. Generator and async function reading only arguments.length never retain surplus args
	// across yield/await (NeedsExtra is false), while still reporting the exact argc.
	tracked = nil
	evalHelperTestScript(t, cx, "extra-argslength-only.js", `
		function* genArgsLen(a) {
			yield arguments.length;
			return arguments["length"];
		}
		var g8 = genArgsLen(1, track({ big: 13 }), track({ big: 14 }));
		if (g8.next().value !== 3) throw new Error("unexpected genArgsLen yield");

		var resolveAsync;
		var asyncPromise = (async function(a) {
			await new Promise(r => { resolveAsync = r; });
			return arguments.length;
		})(2, track({ big: 15 }), track({ big: 16 }));
	`)
	waitForAllWeakNil(t, tracked, "surplus args in arguments.length-only coroutines")
	evalHelperTestScript(t, cx, "extra-argslength-only2.js", `
		if (g8.next().value !== 3) throw new Error("unexpected genArgsLen return");
		var asyncDone = false;
		var asyncRes = 0;
		asyncPromise.then(v => { asyncRes = v; asyncDone = true; });
		resolveAsync();
	`)
	cx.RunJobs()
	evalHelperTestScript(t, cx, "extra-argslength-only3.js", `
		if (!asyncDone || asyncRes !== 3) throw new Error("unexpected async arguments.length: " + asyncRes);
	`)

	// 9. Non-capturing direct eval before yield releases unused parameters and unmapped arguments.
	tracked = nil
	evalHelperTestScript(t, cx, "extra-eval-noncapturing.js", `
		function* genSloppyEval(a) {
			eval("1");
			yield 1;
			return 2;
		}
		function* genStrictEval(a) {
			"use strict";
			eval("1");
			yield 1;
			return 2;
		}
		var g9 = genSloppyEval(track({ big: 17 }), track({ big: 18 }));
		if (g9.next().value !== 1) throw new Error("unexpected genSloppyEval yield");
		var g10 = genStrictEval(track({ big: 19 }), track({ big: 20 }));
		if (g10.next().value !== 1) throw new Error("unexpected genStrictEval yield");
	`)
	waitForAllWeakNil(t, tracked, "unused params and arguments after non-capturing direct eval")
	evalHelperTestScript(t, cx, "extra-eval-noncapturing2.js", `
		if (g9.next().value !== 2) throw new Error("unexpected genSloppyEval return");
		if (g10.next().value !== 2) throw new Error("unexpected genStrictEval return");
	`)

	// 10. O(1) LazyArgsReg clears gen.extra on suspension even with many EvalScopes once
	// lazy arguments has been overwritten.
	tracked = nil
	evalHelperTestScript(t, cx, "extra-lazyargs-many-evals.js", `
		function* genManyEvals(a) {
			{ function arguments() { return 1; } }
			if (false) {
				eval("1"); eval("2"); eval("3"); eval("4");
				eval("5"); eval("6"); eval("7"); eval("8");
			}
			yield a;
			return eval("arguments()");
		}
		var g11 = genManyEvals(11, track({ big: 21 }), track({ big: 22 }));
		if (g11.next().value !== 11) throw new Error("unexpected genManyEvals yield");
	`)
	waitForAllWeakNil(t, tracked, "extra args with many EvalScopes after lazy arguments overwritten")
	evalHelperTestScript(t, cx, "extra-lazyargs-many-evals2.js", `
		if (g11.next().value !== 1) throw new Error("unexpected genManyEvals return");
	`)
}

func TestForInDeletedKeysNotRetainedAcrossProto(t *testing.T) {
	cx := newTestContext(t)
	evalHelperTestScript(t, cx, "forin-retention.js", `
		var proto = { protoKey1: 1, protoKey2: 2 };
		function* walk() {
			let obj = Object.create(proto);
			obj[0] = "idx0";
			obj[1] = "idx1";
			let names = [];
			for (let i = 0; i < 400; i++) {
				let k = "forin_ephemeral_key_" + i + "_suffix";
				obj[k] = i;
				names.push(k);
			}
			for (let k in obj) {
				if (k === "0") {
					// Delete index 1 (so n > 0 in forInVisitReceiver) and all 400 string keys.
					delete obj[1];
					for (let j = 0; j < names.length; j++) {
						delete obj[names[j]];
					}
					names = null;
					obj = null;
				}
				if (k === "protoKey1") {
					yield k;
				}
			}
		}
		var g = walk();
		var first = g.next();
		if (first.value !== "protoKey1" || first.done) throw new Error("unexpected yield: " + first.value);
	`)

	before := engine.InternedCount(cx)
	var after int
	for round := range 20 {
		runtime.GC()
		// Trigger the interned-string weak table sweep with one temporary key per round.
		evalHelperTestScript(t, cx, "forin-sweep.js", fmt.Sprintf(`(function() { var o = {}; o["forin_sweep_%d_" + "x".repeat(64 * 1024)] = 1; })();`, round))
		after = engine.InternedCount(cx)
		if after <= before-300 {
			break
		}
	}
	// After deleting all 400 dynamic keys on the receiver and advancing to proto,
	// neither it.missing[n:] nor it.visited should retain those deleted PropKeys.
	if after > before-300 {
		t.Errorf("InternedCount(cx) = %d after GC (was %d); deleted for-in keys are still retained", after, before)
	}

	evalHelperTestScript(t, cx, "forin-retention2.js", `
		var end = g.next();
		if (!end.done) throw new Error("expected for-in generator to finish");
	`)
}

func TestForInMissingBackingShrinks(t *testing.T) {
	cx := newTestContext(t)
	gVal, err := runScript(cx, "forin-missing-shrink.js", `
		var proto = { 1: "protoIdx1", protoKey1: 1 };
		function* walk() {
			let obj = Object.create(proto);
			obj[0] = "idx0";
			obj[1] = "idx1";
			let names = [];
			for (let i = 0; i < 500; i++) {
				let k = "forin_shrink_key_" + i;
				obj[k] = i;
				names.push(k);
			}
			obj.lastOwn = "stay";
			for (let k in obj) {
				if (k === "0") {
					delete obj[1];
					for (let j = 0; j < names.length; j++) {
						delete obj[names[j]];
					}
					names = null;
				}
				if (k === "lastOwn") {
					yield k;
				}
				if (k === "1" || k === "protoKey1") {
					yield k;
				}
			}
		}
		var g = walk();
		var r1 = g.next();
		if (r1.value !== "lastOwn" || r1.done) throw new Error("unexpected first yield: " + r1.value);
		g;
	`)
	if err != nil {
		t.Fatalf("runScript: %v", err)
	}
	wOldBacking, oldLen, oldCap := engine.GeneratorForInMissingWeak(gVal)
	if wOldBacking.Value() == nil || oldLen < 500 || oldCap < 500 {
		t.Fatalf("forIn.missing before proto transition = (len=%d, cap=%d), want >= 500", oldLen, oldCap)
	}

	// Advance into prototype traversal, which calls forInVisitReceiver and must shrink it.missing.
	evalHelperTestScript(t, cx, "forin-missing-shrink2.js", `
		var r2 = g.next();
		if (r2.value !== "1" || r2.done) throw new Error("unexpected second yield: " + r2.value);
	`)
	_, newLen, newCap := engine.GeneratorForInMissingWeak(gVal)
	if newLen != 1 || newCap > 64 {
		t.Errorf("forIn.missing after proto transition = (len=%d, cap=%d), want len=1, cap<=64", newLen, newCap)
	}
	for range 20 {
		runtime.GC()
		if wOldBacking.Value() == nil {
			break
		}
	}
	if wOldBacking.Value() != nil {
		t.Error("forIn.missing retained oversized backing array after transitioning to prototype")
	}
	evalHelperTestScript(t, cx, "forin-missing-shrink3.js", `
		var r3 = g.next();
		if (r3.value !== "protoKey1" || r3.done) throw new Error("unexpected third yield: " + r3.value);
		var end = g.next();
		if (!end.done) throw new Error("expected generator to finish");
	`)
	runtime.KeepAlive(gVal)
}

func TestMultiRegUnconditionalWritesClearedAtSuspension(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "multireg-def.js", `
		const target = { m() { return 7; } };
		function* gen() {
			let keep = 1;
			{
				let a = track({ x: 1 });
				let b = track({ x: 2 });
				let c = track({ x: 3 });
				keep += a.x + b.x + c.x;
			}
			yield keep;
			// OpGetMethod writes r, r+1; OpGetIterator writes r, r+1; OpAutoAccessor writes r, r+1, r+2.
			keep += target.m();
			for (const v of [10]) {
				keep += v;
			}
			class C { accessor p = 1; }
			return keep + new C().p;
		}
		var g = gen();
		var first = g.next();
		if (first.value !== 7 || first.done) throw new Error("unexpected first yield: " + first.value);
	`)

	waitForAllWeakNil(t, tracked, "dead registers overwritten by multi-register ops after yield")

	evalHelperTestScript(t, cx, "multireg-def2.js", `
		var second = g.next();
		if (second.value !== 25 || !second.done) throw new Error("unexpected return: " + second.value);
	`)
}

func TestFinallyAndDisposeReleasePreviousValuesAcrossSuspension(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "finally-dispose.js", `
		function* genFinally() {
			let sum = 0;
			for (let i = 0; i < 2; i++) {
				try {
					let payload = track({ n: i + 1 });
					sum += payload.n;
					if (i === 0) {
						throw payload;
					}
				} catch (e) {
					sum += e.n;
				} finally {
					if (i === 1) {
						yield sum;
					}
				}
			}
			return sum;
		}
		var gf = genFinally();
		var r1 = gf.next();
		if (r1.value !== 4 || r1.done) throw new Error("unexpected finally yield: " + r1.value);
	`)

	waitForAllWeakNil(t, tracked, "previous iteration exception/value in try/finally across yield")

	evalHelperTestScript(t, cx, "finally-dispose2.js", `
		var r2 = gf.next();
		if (r2.value !== 4 || !r2.done) throw new Error("unexpected finally return: " + r2.value);
	`)

	tracked = nil
	evalHelperTestScript(t, cx, "await-using-loop.js", `
		var resolveStep;
		async function runLoop() {
			let sum = 0;
			for (let i = 0; i < 2; i++) {
				await using res = track({
					n: i + 1,
					[Symbol.asyncDispose]() {
						if (i === 0) {
							return Promise.resolve(track({ disposed: 1 }));
						}
						return new Promise(r => { resolveStep = r; });
					}
				});
				sum += res.n;
			}
			return sum;
		}
		var out = runLoop();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}

	waitForAllWeakNil(t, tracked, "previous iteration await-using resource and dispose value")

	evalHelperTestScript(t, cx, "await-using-loop2.js", `
		var result = 0;
		out.then(v => { result = v; });
		resolveStep();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "await-using-loop3.js", `
		if (result !== 3) throw new Error("unexpected await-using loop result: " + result);
	`)
}

func TestOpRegExpArgDoesNotPinDeadRegisterAcrossAwait(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "regexp-arg.js", `
		var resolveP;
		var pending = new Promise(r => { resolveP = r; });
		async function run() {
			let s;
			{
				let dead1 = track({ s: "a" });
				let dead2 = track({ s: "b" });
				let dead3 = track({ s: "c" });
				s = dead1.s + dead2.s + dead3.s;
			}
			return s.replace(/a/, await pending);
		}
		var out = run();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}

	waitForAllWeakNil(t, tracked, "dead prior-block register across await before OpRegExpArg")

	evalHelperTestScript(t, cx, "regexp-arg2.js", `
		var result = "";
		out.then(v => { result = v; });
		resolveP("X");
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "regexp-arg3.js", `
		if (result !== "Xbc") throw new Error("unexpected replace result: " + result);
	`)
}

func TestByValueAndClosedUpvalsReleasedAtSuspension(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "upval-liveness.js", `
		function* gen() {
			let keep = 1;
			// ByValue capture: dead after closure creation and use.
			{
				const bv = track({ n: 10 });
				let fn = () => bv.n;
				keep += fn();
				fn = null;
			}
			// By-reference capture closed by OpCloseUpvals before yield.
			{
				let br = track({ n: 20 });
				let fn = () => {
					let n = br.n;
					br = null;
					return n;
				};
				keep += fn();
				fn = null;
			}
			// By-reference capture still open across yield must remain live and functional.
			let live = { n: 5 };
			let reader = () => ++live.n;
			yield [keep, reader];
			return live.n + reader();
		}
		var g = gen();
		var first = g.next();
		if (first.value[0] !== 31 || first.done) throw new Error("unexpected yield: " + first.value[0]);
		var reader = first.value[1];
		first = null;
		if (reader() !== 6) throw new Error("open upvalue corrupted during suspension");
	`)

	waitForAllWeakNil(t, tracked, "by-value and closed by-ref captured locals across yield")

	evalHelperTestScript(t, cx, "upval-liveness2.js", `
		var second = g.next();
		if (second.value !== 13 || !second.done) throw new Error("unexpected return: " + second.value);
	`)
}

func TestGeneratorCloseValueClearedOnCaughtIteratorCloseThrow(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	// Sync generator: IteratorClose throws and is caught.
	evalHelperTestScript(t, cx, "closeval-sync.js", `
		function* gen() {
			try {
				for (const x of {
					[Symbol.iterator]() {
						return {
							next() { return { value: 1, done: false }; },
							return() { throw new Error("close boom"); }
						};
					}
				}) {
					yield x;
				}
			} catch (e) {
				yield "caught:" + e.message;
			}
		}
		var g = gen();
		if (g.next().value !== 1) throw new Error("expected 1");
		var r = g.return(track({ secret: 1 }));
		if (r.value !== "caught:close boom" || r.done) throw new Error("unexpected caught yield: " + r.value);
		r = null;
	`)

	waitForAllWeakNil(t, tracked, "sync generator closeValue after caught IteratorClose throw")

	evalHelperTestScript(t, cx, "closeval-sync2.js", `
		if (!g.next().done) throw new Error("expected generator completion");
	`)

	// Async generator: AsyncIteratorClose throws and is caught.
	tracked = nil
	evalHelperTestScript(t, cx, "closeval-async.js", `
		async function* agen() {
			try {
				for await (const x of {
					[Symbol.asyncIterator]() {
						return {
							next() { return Promise.resolve({ value: 2, done: false }); },
							return() { return Promise.reject(new Error("async close boom")); }
						};
					}
				}) {
					yield x;
				}
			} catch (e) {
				yield "caught:" + e.message;
			}
		}
		var ag = agen();
		var p1 = ag.next();
		var got1 = 0;
		p1.then(v => { got1 = v.value; });
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "closeval-async2.js", `
		if (got1 !== 2) throw new Error("expected 2, got " + got1);
		var got2 = "";
		ag.return(track({ secret: 2 })).then(v => { got2 = v.value; });
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "closeval-async3.js", `
		if (got2 !== "caught:async close boom") throw new Error("unexpected async caught yield: " + got2);
	`)

	waitForAllWeakNil(t, tracked, "async generator closeValue after caught AsyncIteratorClose throw")

	evalHelperTestScript(t, cx, "closeval-async4.js", `
		var done = false;
		ag.next().then(v => { done = v.done; });
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "closeval-async5.js", `
		if (!done) throw new Error("expected async generator completion");
	`)
	if got := engine.AsyncGenQueueBackingCap(cx.Get(cx.GlobalObject().Object(), cx.KeyOfString("ag"))); got != 0 {
		t.Errorf("completed async generator queue backing cap = %d, want 0", got)
	}
}

func TestIterNextAndIterCloseReleaseNextMethodRegister(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "iter-next-release.js", `
		function makeCustom(limit) {
			let i = 0;
			let heavy = track({ payload: limit });
			let nextFn = function() {
				if (i++ < limit) return { value: heavy.payload, done: false };
				return { value: undefined, done: true };
			};
			return {
				[Symbol.iterator]() {
					return { next: nextFn };
				}
			};
		}
		function* gen() {
			let sum = 0;
			// 1. Generic OpIterNext finishing via iterDone.
			for (const x of makeCustom(1)) {
				sum += x;
			}
			// 2. Generic OpIterClose via early break.
			for (const x of makeCustom(5)) {
				sum += x;
				break;
			}
			// 3. OpIterNextPair finishing via PairDone.
			let arr = [track({ pair: 1 })];
			for (const [k, v] of arr.entries()) {
				sum += k + v.pair;
			}
			arr = null;
			yield sum;
			return sum + 1;
		}
		var g = gen();
		var first = g.next();
		if (first.value !== 7 || first.done) throw new Error("unexpected yield: " + first.value);
	`)

	waitForAllWeakNil(t, tracked, "iterator next method closures and pair array after completion/close")

	evalHelperTestScript(t, cx, "iter-next-release2.js", `
		var second = g.next();
		if (second.value !== 8 || !second.done) throw new Error("unexpected return: " + second.value);
	`)
}

func TestFillClosureUpvalsReusesExistingWithoutReallocatingOpenSlice(t *testing.T) {
	cx := newTestContext(t)
	var headBefore, headAfter **heap.Upvalue
	cx.Define(cx.GlobalObject().Object(), cx.Intern("snapBefore"), cx.NewFunction("snapBefore", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		headBefore = engine.OpenUpvalsHead(cx)
		return heap.Undefined
	}), heap.FlagsData)
	cx.Define(cx.GlobalObject().Object(), cx.Intern("snapAfter"), cx.NewFunction("snapAfter", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		headAfter = engine.OpenUpvalsHead(cx)
		return heap.Undefined
	}), heap.FlagsData)

	// Build a function with 20 captured mutable locals (> small-closure threshold) plus
	// higher-index open upvalues in the same frame so fillClosureUpvals hits the existing-upvalue
	// lookup path (d.Local == true and captures[0].index <= open[len(open)-1].Index()).
	var sb strings.Builder
	sb.WriteString("function run() {\n")
	for i := range 20 {
		fmt.Fprintf(&sb, "let v%d = %d;\n", i, i)
	}
	sb.WriteString("let high = 100;\n")
	sb.WriteString("let holdHigh = () => ++high;\n")
	// Populate openUpvals with v0..v19 and high.
	sb.WriteString("let first = () => ")
	for i := range 20 {
		if i > 0 {
			sb.WriteString(" + ")
		}
		fmt.Fprintf(&sb, "(++v%d)", i)
	}
	sb.WriteString(";\n")
	sb.WriteString("snapBefore();\n")
	sb.WriteString("let last;\n")
	sb.WriteString("for (let k = 0; k < 50; k++) {\n\tlast = () => ")
	for i := range 20 {
		if i > 0 {
			sb.WriteString(" + ")
		}
		fmt.Fprintf(&sb, "(++v%d)", i)
	}
	sb.WriteString(";\n}\n")
	sb.WriteString("snapAfter();\n")
	sb.WriteString("return first() + last() + holdHigh();\n")
	sb.WriteString("}\n")
	sb.WriteString("var out = run();\n")

	evalHelperTestScript(t, cx, "fill-upvals-reuse.js", sb.String())
	if headBefore == nil || headAfter == nil {
		t.Fatalf("expected non-empty openUpvals slice (before=%v, after=%v)", headBefore, headAfter)
	}
	if headBefore != headAfter {
		t.Errorf("openUpvals backing array was reallocated during existing-upvalue reuse (before=%p, after=%p)", headBefore, headAfter)
	}
	// first(): sum(1..20) = 210; last(): sum(2..21) = 230; holdHigh(): 101 => 541.
	evalHelperTestScript(t, cx, "fill-upvals-reuse2.js", `
		if (out !== 541) throw new Error("unexpected result: " + out);
	`)
}

func TestIterReturnReleasesNextMethodWhileSuspended(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "iter-return-next.js", `
		var resolveReturn;
		function makeAsyncIterable() {
			let heavy = track({ marker: "next-closure" });
			let nextFn = function() {
				return Promise.resolve({ value: heavy.marker.length, done: false });
			};
			let returnFn = function() {
				return new Promise(r => { resolveReturn = r; });
			};
			return {
				[Symbol.asyncIterator]() {
					return { next: nextFn, return: returnFn };
				}
			};
		}
		async function run() {
			if (false) eval("");
			let got = 0;
			for await (const n of makeAsyncIterable()) {
				got = n;
				break;
			}
			return got;
		}
		var out = run();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}

	waitForAllWeakNil(t, tracked, "next method closure while awaiting it.return()")

	evalHelperTestScript(t, cx, "iter-return-next2.js", `
		var result = 0;
		out.then(v => { result = v; });
		resolveReturn({ value: undefined, done: true });
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "iter-return-next3.js", `
		if (result !== 12) throw new Error("unexpected result: " + result);
	`)
}

func TestInitialYieldClearsDiscardSlot(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "initial-yield-discard.js", `
		var holder = {
			set prop(v) {
				return track({ discardedSetterReturn: v });
			}
		};
		function* gen(x = (holder.prop = 7)) {
			yield x;
		}
		var g = gen();
	`)

	waitForAllWeakNil(t, tracked, "discarded setter return value in suspendedStart")

	evalHelperTestScript(t, cx, "initial-yield-discard2.js", `
		var r = g.next();
		if (r.value !== 7 || r.done) throw new Error("unexpected yield: " + r.value);
		if (!g.next().done) throw new Error("expected generator completion");
	`)
}

func TestYieldAwaitAndYieldStarExcludeFreshOutputTemp(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	// 1. yield in a dynamic-scope generator where a prior discarded call writes into dst.
	evalHelperTestScript(t, cx, "f12-yield.js", `
		function* genYield() {
			if (false) eval("");
			track({ discarded: "yield" });
			yield 11;
			return 22;
		}
		var gy = genYield();
		var ry = gy.next();
		if (ry.value !== 11 || ry.done) throw new Error("unexpected yield: " + ry.value);
	`)
	waitForAllWeakNil(t, tracked, "discarded value in reused yield dst temp")
	evalHelperTestScript(t, cx, "f12-yield2.js", `
		if (gy.next().value !== 22) throw new Error("unexpected generator return");
	`)

	// 2. await in a dynamic-scope async function where a prior discarded call writes into dst.
	tracked = nil
	evalHelperTestScript(t, cx, "f12-await.js", `
		var resolveA;
		var pendingA = new Promise(r => { resolveA = r; });
		async function runAwait() {
			if (false) eval("");
			track({ discarded: "await" });
			await pendingA;
			return 33;
		}
		var pa = runAwait();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	waitForAllWeakNil(t, tracked, "discarded value in reused await dst temp")
	evalHelperTestScript(t, cx, "f12-await2.js", `
		var resA = 0;
		pa.then(v => { resA = v; });
		resolveA(1);
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "f12-await3.js", `
		if (resA !== 33) throw new Error("unexpected await result: " + resA);
	`)

	// 3. yield* in a dynamic-scope generator where a prior discarded call writes into dst.
	tracked = nil
	evalHelperTestScript(t, cx, "f12-yield-star.js", `
		function* inner() {
			yield 44;
			return 55;
		}
		function* genStar() {
			if (false) eval("");
			track({ discarded: "yield-star" });
			yield* inner();
			return 66;
		}
		var gs = genStar();
		var rs = gs.next();
		if (rs.value !== 44 || rs.done) throw new Error("unexpected yield*: " + rs.value);
	`)
	waitForAllWeakNil(t, tracked, "discarded value in reused yield* dst temp")
	evalHelperTestScript(t, cx, "f12-yield-star2.js", `
		if (gs.next().value !== 66) throw new Error("unexpected yield* return");
	`)

	// 4. Non-fresh local assignment target must preserve its prior value if await rejects.
	evalHelperTestScript(t, cx, "f12-nonfresh.js", `
		var kept = "";
		async function runNonFresh() {
			if (false) eval("");
			let x = "preserved";
			try {
				x = await Promise.reject(new Error("boom"));
			} catch (e) {
				return x;
			}
		}
		runNonFresh().then(v => { kept = v; });
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "f12-nonfresh2.js", `
		if (kept !== "preserved") throw new Error("expected preserved local, got: " + kept);
	`)
}

func TestForAwaitReleasesIterOnNormalExitAndValueOnAbruptExit(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	// (a) Normal completion releases iterator registers before a subsequent await.
	evalHelperTestScript(t, cx, "f13-normal.js", `
		var resolveAfter;
		var pendingAfter = new Promise(r => { resolveAfter = r; });
		function makeOneShot() {
			let done = false;
			let heavy = track({ marker: "iter-state" });
			let iter = track({
				next() {
					if (!done) {
						done = true;
						return Promise.resolve({ value: heavy.marker.length, done: false });
					}
					return Promise.resolve({ value: undefined, done: true });
				}
			});
			return { [Symbol.asyncIterator]() { return iter; } };
		}
		async function runNormal() {
			if (false) eval("");
			let sum = 0;
			for await (const n of makeOneShot()) {
				sum += n;
			}
			// Nested try blocks allocate catch registers over the former iterator slots
			// without writing them, keeping those slots below the subsequent await's watermark.
			try {
				try {
					sum += await pendingAfter;
				} catch (e2) {}
			} catch (e1) {}
			return sum;
		}
		var pNormal = runNormal();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	waitForAllWeakNil(t, tracked, "for-await iterator registers after normal loop completion")
	evalHelperTestScript(t, cx, "f13-normal2.js", `
		var resNormal = 0;
		pNormal.then(v => { resNormal = v; });
		resolveAfter(4);
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "f13-normal3.js", `
		if (resNormal !== 14) throw new Error("unexpected normal result: " + resNormal);
	`)

	// (b) break exit clears c.valueReg before awaiting return().
	tracked = nil
	evalHelperTestScript(t, cx, "f13-break.js", `
		var resolveBreakReturn;
		function makeBreakIterable() {
			return {
				[Symbol.asyncIterator]() {
					return {
						next() {
							return Promise.resolve({ value: track({ v: 15 }), done: false });
						},
						return() {
							return new Promise(r => { resolveBreakReturn = r; });
						}
					};
				}
			};
		}
		async function runBreak() {
			if (false) eval("");
			let got = 0;
			for await (const { v } of makeBreakIterable()) {
				got = v;
				break;
			}
			return got;
		}
		var pBreak = runBreak();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	waitForAllWeakNil(t, tracked, "for-await c.valueReg while awaiting return() on break")
	evalHelperTestScript(t, cx, "f13-break2.js", `
		var resBreak = 0;
		pBreak.then(v => { resBreak = v; });
		resolveBreakReturn({ value: undefined, done: true });
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "f13-break3.js", `
		if (resBreak !== 15) throw new Error("unexpected break result: " + resBreak);
	`)

	// (c) throw exit clears c.valueReg before awaiting return().
	tracked = nil
	evalHelperTestScript(t, cx, "f13-throw.js", `
		var resolveThrowReturn;
		function makeThrowIterable() {
			return {
				[Symbol.asyncIterator]() {
					return {
						next() {
							return Promise.resolve({ value: track({ v: 25 }), done: false });
						},
						return() {
							return new Promise(r => { resolveThrowReturn = r; });
						}
					};
				}
			};
		}
		async function runThrow() {
			if (false) eval("");
			try {
				for await (const { v } of makeThrowIterable()) {
					throw new Error("stop:" + v);
				}
			} catch (e) {
				return e.message;
			}
		}
		var pThrow = runThrow();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	waitForAllWeakNil(t, tracked, "for-await c.valueReg while awaiting return() on throw")
	evalHelperTestScript(t, cx, "f13-throw2.js", `
		var resThrow = "";
		pThrow.then(v => { resThrow = v; });
		resolveThrowReturn({ value: undefined, done: true });
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "f13-throw3.js", `
		if (resThrow !== "stop:25") throw new Error("unexpected throw result: " + resThrow);
	`)
}

func TestManySuspensionsAndLoopReleaseDeadNonTailRegs(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	// Exceed the old linear bytecode-insertion budget with many dead locals and many yields,
	// plus a loop holding a dead non-tail object across yield and await.
	var sb strings.Builder
	sb.WriteString("function* manyGen() {\n")
	for i := range 80 {
		fmt.Fprintf(&sb, "let dead%d = track({ id: %d });\n", i, i)
	}
	sb.WriteString("let keep = dead0.id + dead79.id;\n")
	sb.WriteString("for (let i = 0; i < 2; i++) {\n")
	sb.WriteString("\tlet loopDead = track({ iter: i });\n")
	sb.WriteString("\tkeep += loopDead.iter;\n")
	sb.WriteString("\tyield keep;\n")
	sb.WriteString("}\n")
	for range 120 {
		sb.WriteString("yield keep;\n")
	}
	sb.WriteString("return keep;\n}\n")
	sb.WriteString(`
		var mg = manyGen();
		var r1 = mg.next();
		if (r1.value !== 79 || r1.done) throw new Error("unexpected first yield: " + r1.value);
		var r2 = mg.next();
		if (r2.value !== 80 || r2.done) throw new Error("unexpected second yield: " + r2.value);
		var r3 = mg.next();
		if (r3.value !== 80 || r3.done) throw new Error("unexpected third yield: " + r3.value);
	`)

	evalHelperTestScript(t, cx, "many-suspensions.js", sb.String())
	waitForAllWeakNil(t, tracked, "dead non-tail locals across many yields and loop suspension")

	evalHelperTestScript(t, cx, "many-suspensions-finish.js", `
		var last;
		for (let i = 0; i < 120; i++) {
			last = mg.next();
		}
		if (!last.done || last.value !== 80) throw new Error("unexpected final return: " + last.value);
	`)

	// Async loop with dead non-tail register across await.
	tracked = nil
	evalHelperTestScript(t, cx, "many-await.js", `
		var resolvers = [];
		function nextPromise() {
			return new Promise(r => { resolvers.push(r); });
		}
		async function runAsyncLoop() {
			let acc = 0;
			for (let i = 0; i < 2; i++) {
				let dead = track({ payload: i + 10 });
				let live = acc + dead.payload;
				acc = live + (await nextPromise());
			}
			return acc;
		}
		var ap = runAsyncLoop();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	waitForAllWeakNil(t, tracked, "dead non-tail local across await in loop")

	evalHelperTestScript(t, cx, "many-await-finish.js", `
		var asyncOut = 0;
		ap.then(v => { asyncOut = v; });
		resolvers[0](1);
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "many-await-finish2.js", `
		resolvers[1](2);
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "many-await-finish3.js", `
		if (asyncOut !== 24) throw new Error("unexpected async loop result: " + asyncOut);
	`)
}

func TestYieldAndAwaitClearDiscardSlot(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	// Setter return values are written to the +1 discard slot regs[fp.Nregs()].
	evalHelperTestScript(t, cx, "yield-discard.js", `
		var holder = {
			set prop(v) {
				return track({ discarded: v });
			}
		};
		function* gen() {
			let keep = 5;
			holder.prop = 1;
			yield keep;
			return keep + 1;
		}
		var g = gen();
		if (g.next().value !== 5) throw new Error("unexpected yield");
	`)
	waitForAllWeakNil(t, tracked, "discard slot across yield")
	evalHelperTestScript(t, cx, "yield-discard2.js", `
		if (g.next().value !== 6) throw new Error("unexpected return");
	`)

	tracked = nil
	evalHelperTestScript(t, cx, "await-discard.js", `
		var resolveP;
		var pending = new Promise(r => { resolveP = r; });
		async function run() {
			let keep = 9;
			holder.prop = 2;
			let v = await pending;
			return keep + v;
		}
		var out = run();
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	waitForAllWeakNil(t, tracked, "discard slot across await")
	evalHelperTestScript(t, cx, "await-discard2.js", `
		var res = 0;
		out.then(v => { res = v; });
		resolveP(3);
	`)
	if _, err := cx.RunJobs(); err != nil {
		t.Fatalf("RunJobs: %v", err)
	}
	evalHelperTestScript(t, cx, "await-discard3.js", `
		if (res !== 12) throw new Error("unexpected await result: " + res);
	`)
}

func TestGeneratorCloseValueClearedOnCaughtFinallyThrow(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	defineTrackAll(cx, &tracked)

	evalHelperTestScript(t, cx, "closeval-finally-catch.js", `
		function* gen() {
			try {
				try {
					yield 1;
				} finally {
					throw new Error("finally override");
				}
			} catch (e) {
				yield "caught:" + e.message;
			}
			return "done";
		}
		var g = gen();
		if (g.next().value !== 1) throw new Error("expected 1");
		var r = g.return(track({ secret: "close-payload" }));
		if (r.value !== "caught:finally override" || r.done) throw new Error("unexpected yield: " + r.value);
		r = null;
	`)

	waitForAllWeakNil(t, tracked, "generator closeValue after finally throw caught by outer catch")

	evalHelperTestScript(t, cx, "closeval-finally-catch2.js", `
		var end = g.next();
		if (!end.done || end.value !== "done") throw new Error("unexpected completion: " + end.value);
	`)
}

func TestSuspendedReleasesExitedBlockIteratorsAndEvalDefs(t *testing.T) {
	for _, padRegs := range []int{0, 70} {
		t.Run(fmt.Sprintf("NumRegsPad%d", padRegs), func(t *testing.T) {
			cx := newTestContext(t)
			var tracked []weak.Pointer[heap.Object]
			defineTrackAll(cx, &tracked)

			var pad strings.Builder
			for i := range padRegs {
				fmt.Fprintf(&pad, "let pad%d = %d;\n", i, i)
			}

			// 1. Generator: exited block, completed for-of, for-in, and pair-destructuring for-of.
			evalHelperTestScript(t, cx, "gen-tighten.js", fmt.Sprintf(`
				function* gen() {
					%s
					let sum = 0;
					{
						let dead = track({ v: 1 });
						sum += dead.v;
					}
					for (const item of [track({ v: 2 })]) {
						sum += item.v;
					}
					const obj = track({ a: 3 });
					for (const k in obj) {
						sum += obj[k];
					}
					const m = new Map([[track({ v: 4 }), track({ v: 5 })]]);
					for (const [k, v] of m) {
						sum += k.v + v.v;
					}
					yield sum;
					return sum + 1;
				}
				var g = gen();
				var r1 = g.next();
				if (r1.value !== 15 || r1.done) throw new Error("unexpected first yield: " + r1.value);
			`, pad.String()))

			waitForAllWeakNil(t, tracked, "generator dead locals and iterators across yield")

			evalHelperTestScript(t, cx, "gen-tighten2.js", `
				var r2 = g.next();
				if (r2.value !== 16 || !r2.done) throw new Error("unexpected return: " + r2.value);
			`)

			// 2. Generator: dead exited-block register reused as OpCallEval / OpCallEvalSpread destination.
			tracked = nil
			evalHelperTestScript(t, cx, "gen-evaldef.js", fmt.Sprintf(`
				function* genEval() {
					%s
					let sum = 0;
					{
						let dead1 = track({ v: 1 });
						let dead2 = track({ v: 2 });
						sum += dead1.v + dead2.v;
					}
					yield sum;
					const args = ["20"];
					return sum + eval("10") + eval(...args);
				}
				var ge = genEval();
				var re1 = ge.next();
				if (re1.value !== 3 || re1.done) throw new Error("unexpected eval yield: " + re1.value);
			`, pad.String()))

			waitForAllWeakNil(t, tracked, "generator dead locals before OpCallEval/OpCallEvalSpread")

			evalHelperTestScript(t, cx, "gen-evaldef2.js", `
				var re2 = ge.next();
				if (re2.value !== 33 || !re2.done) throw new Error("unexpected eval return: " + re2.value);
			`)

			// 3. Async function: exited block, completed iterators, and OpCallEval/OpCallEvalSpread across await.
			tracked = nil
			evalHelperTestScript(t, cx, "async-tighten.js", fmt.Sprintf(`
				var resolveP;
				var pending = new Promise(r => { resolveP = r; });
				async function run() {
					%s
					let sum = 0;
					{
						let dead = track({ v: 1 });
						sum += dead.v;
					}
					for (const item of [track({ v: 2 })]) {
						sum += item.v;
					}
					const obj = track({ a: 3 });
					for (const k in obj) {
						sum += obj[k];
					}
					const m = new Map([[track({ v: 4 }), track({ v: 5 })]]);
					for (const [k, v] of m) {
						sum += k.v + v.v;
					}
					let awaited = await pending;
					return sum + awaited;
				}
				var out = run();
			`, pad.String()))
			if _, err := cx.RunJobs(); err != nil {
				t.Fatalf("RunJobs: %v", err)
			}

			waitForAllWeakNil(t, tracked, "async function dead locals and iterators across await")

			evalHelperTestScript(t, cx, "async-tighten2.js", `
				var asyncRes = 0;
				out.then(v => { asyncRes = v; });
				resolveP(100);
			`)
			if _, err := cx.RunJobs(); err != nil {
				t.Fatalf("RunJobs: %v", err)
			}
			evalHelperTestScript(t, cx, "async-tighten3.js", `
				if (asyncRes !== 115) throw new Error("unexpected async result: " + asyncRes);
			`)

			tracked = nil
			evalHelperTestScript(t, cx, "async-evaldef.js", fmt.Sprintf(`
				var resolveP2;
				var pending2 = new Promise(r => { resolveP2 = r; });
				async function runEval() {
					%s
					let sum = 0;
					{
						let dead1 = track({ v: 1 });
						let dead2 = track({ v: 2 });
						sum += dead1.v + dead2.v;
					}
					let awaited = await pending2;
					const args = ["20"];
					return sum + awaited + eval("10") + eval(...args);
				}
				var out2 = runEval();
			`, pad.String()))
			if _, err := cx.RunJobs(); err != nil {
				t.Fatalf("RunJobs: %v", err)
			}

			waitForAllWeakNil(t, tracked, "async function dead locals before OpCallEval/OpCallEvalSpread")

			evalHelperTestScript(t, cx, "async-evaldef2.js", `
				var asyncEvalRes = 0;
				out2.then(v => { asyncEvalRes = v; });
				resolveP2(100);
			`)
			if _, err := cx.RunJobs(); err != nil {
				t.Fatalf("RunJobs: %v", err)
			}
			evalHelperTestScript(t, cx, "async-evaldef3.js", `
				if (asyncEvalRes !== 133) throw new Error("unexpected async eval result: " + asyncEvalRes);
			`)
		})
	}
}

func TestAwaitUsingDisposeErrorReleasesReturnValue(t *testing.T) {
	t.Run("AsyncRejection", func(t *testing.T) {
		cx := newTestContext(t)
		var tracked weak.Pointer[heap.Object]
		cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
			if len(args) > 0 && args[0].IsObject() {
				tracked = weak.Make(args[0].Object())
			}
			return args[0]
		}), heap.FlagsData)

		evalHelperTestScript(t, cx, "dispose-reject.js", `
			var rejectB, resolveA;
			var pB = new Promise((_, rej) => { rejectB = rej; });
			var pA = new Promise(res => { resolveA = res; });
			var errB = new Error("reject-b");
			async function run() {
				await using a = { [Symbol.asyncDispose]() { return pA; } };
				await using b = { [Symbol.asyncDispose]() { return pB; } };
				return track({ big: new Array(1024) });
			}
			var out = run();
			rejectB(errB);
		`)
		for {
			ran, err := cx.RunJobs()
			if err != nil {
				t.Fatalf("RunJobs: %v", err)
			}
			if !ran {
				break
			}
		}

		waitForWeakNil(t, tracked, "invalidated return value across pending disposal after async rejection")

		evalHelperTestScript(t, cx, "dispose-reject2.js", `
			var caught;
			out.catch(e => { caught = e; });
			resolveA();
		`)
		for {
			ran, err := cx.RunJobs()
			if err != nil {
				t.Fatalf("RunJobs: %v", err)
			}
			if !ran {
				break
			}
		}
		evalHelperTestScript(t, cx, "dispose-reject3.js", `
			if (caught !== errB) throw new Error("expected errB rejection");
		`)
	})

	t.Run("SyncThrow", func(t *testing.T) {
		cx := newTestContext(t)
		var tracked weak.Pointer[heap.Object]
		cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
			if len(args) > 0 && args[0].IsObject() {
				tracked = weak.Make(args[0].Object())
			}
			return args[0]
		}), heap.FlagsData)

		evalHelperTestScript(t, cx, "dispose-sync.js", `
			var resolveA;
			var pA = new Promise(res => { resolveA = res; });
			var errB = new Error("sync-b");
			async function run() {
				await using a = { [Symbol.asyncDispose]() { return pA; } };
				await using b = { [Symbol.asyncDispose]() { throw errB; } };
				return track({ big: new Array(1024) });
			}
			var out = run();
		`)
		for {
			ran, err := cx.RunJobs()
			if err != nil {
				t.Fatalf("RunJobs: %v", err)
			}
			if !ran {
				break
			}
		}

		waitForWeakNil(t, tracked, "invalidated return value across pending disposal after sync throw")

		evalHelperTestScript(t, cx, "dispose-sync2.js", `
			var caught;
			out.catch(e => { caught = e; });
			resolveA();
		`)
		for {
			ran, err := cx.RunJobs()
			if err != nil {
				t.Fatalf("RunJobs: %v", err)
			}
			if !ran {
				break
			}
		}
		evalHelperTestScript(t, cx, "dispose-sync3.js", `
			if (caught !== errB) throw new Error("expected errB rejection");
		`)
	})
}

func TestMappedArgumentsFlowSensitiveRetention(t *testing.T) {
	t.Run("ExclusiveApplyBranch", func(t *testing.T) {
		cx := newTestContext(t)
		var tracked weak.Pointer[heap.Object]
		cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
			if len(args) > 0 && args[0].IsObject() {
				tracked = weak.Make(args[0].Object())
			}
			return args[0]
		}), heap.FlagsData)

		evalHelperTestScript(t, cx, "mapped-apply.js", `
			function sum(a, b) { return a + b; }
			function* gen(flag, p) {
				if (flag) {
					let n = p.v;
					yield n;
					return n + 1;
				}
				return sum.apply(this, arguments);
			}
			var g = gen(true, track({ v: 10 }));
			if (g.next().value !== 10) throw new Error("unexpected yield");
		`)

		waitForWeakNil(t, tracked, "dead parameter in branch without mapped arguments")

		evalHelperTestScript(t, cx, "mapped-apply2.js", `
			if (g.next().value !== 11) throw new Error("unexpected return");
			var g2 = gen(false, 20);
			if (g2.next().value !== 20) throw new Error("unexpected apply branch result");
		`)
	})

	t.Run("ExclusiveEvalBranch", func(t *testing.T) {
		cx := newTestContext(t)
		var tracked weak.Pointer[heap.Object]
		cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
			if len(args) > 0 && args[0].IsObject() {
				tracked = weak.Make(args[0].Object())
			}
			return args[0]
		}), heap.FlagsData)

		evalHelperTestScript(t, cx, "mapped-eval.js", `
			function* gen(flag, p) {
				if (flag) {
					let n = p.v;
					yield n;
					return n + 1;
				}
				return eval("arguments[1]");
			}
			var g = gen(true, track({ v: 7 }));
			if (g.next().value !== 7) throw new Error("unexpected yield");
		`)

		waitForWeakNil(t, tracked, "dead parameter in branch without direct eval")

		evalHelperTestScript(t, cx, "mapped-eval2.js", `
			if (g.next().value !== 8) throw new Error("unexpected return");
			var g2 = gen(false, 99);
			if (g2.next().value !== 99) throw new Error("unexpected eval branch result");
		`)
	})
}

func TestCoroutineArgumentsLengthReleasesArgs(t *testing.T) {
	cases := []struct {
		name   string
		strict string
	}{
		{
			name:   "Sloppy",
			strict: "",
		},
		{
			name:   "Strict",
			strict: `"use strict";`,
		},
	}
	for _, tc := range cases {
		t.Run("Generator"+tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			var tracked []weak.Pointer[heap.Object]
			cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
				if len(args) > 0 && args[0].IsObject() {
					tracked = append(tracked, weak.Make(args[0].Object()))
				}
				return args[0]
			}), heap.FlagsData)

			evalHelperTestScript(t, cx, "gen-arglen.js", fmt.Sprintf(`
				function* gen(a) {
					%s
					yield a.v;
					return arguments.length;
				}
				var g = gen(track({ v: 5 }), track({ surplus: 1 }));
				if (g.next().value !== 5) throw new Error("unexpected yield");
			`, tc.strict))

			waitForAllWeakNil(t, tracked, "generator arguments across yield when only reading arguments.length")

			evalHelperTestScript(t, cx, "gen-arglen2.js", `
				var r = g.next();
				if (!r.done || r.value !== 2) throw new Error("unexpected arguments.length: " + r.value);
			`)
		})

		t.Run("Async"+tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			var tracked []weak.Pointer[heap.Object]
			cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
				if len(args) > 0 && args[0].IsObject() {
					tracked = append(tracked, weak.Make(args[0].Object()))
				}
				return args[0]
			}), heap.FlagsData)

			evalHelperTestScript(t, cx, "async-arglen.js", fmt.Sprintf(`
				var resolveP;
				var pending = new Promise(r => { resolveP = r; });
				async function run(a) {
					%s
					let n = a.v;
					await pending;
					return n + arguments.length;
				}
				var out = run(track({ v: 10 }), track({ surplus: 1 }));
			`, tc.strict))
			for {
				ran, err := cx.RunJobs()
				if err != nil {
					t.Fatalf("RunJobs: %v", err)
				}
				if !ran {
					break
				}
			}

			waitForAllWeakNil(t, tracked, "async function arguments across await when only reading arguments.length")

			evalHelperTestScript(t, cx, "async-arglen2.js", `
				var res = 0;
				out.then(v => { res = v; });
				resolveP();
			`)
			for {
				ran, err := cx.RunJobs()
				if err != nil {
					t.Fatalf("RunJobs: %v", err)
				}
				if !ran {
					break
				}
			}
			evalHelperTestScript(t, cx, "async-arglen3.js", `
				if (res !== 12) throw new Error("unexpected async result: " + res);
			`)
		})
	}
}

func TestAsyncRestReleasesDeadParamAcrossAwait(t *testing.T) {
	cx := newTestContext(t)
	var deadParam weak.Pointer[heap.Object]
	cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
		if len(args) > 0 && args[0].IsObject() {
			deadParam = weak.Make(args[0].Object())
		}
		return args[0]
	}), heap.FlagsData)

	evalHelperTestScript(t, cx, "rest-await.js", `
		var resolveP;
		var pending = new Promise(r => { resolveP = r; });
		async function run(a, ...rest) {
			let n = a.v;
			let v = await pending;
			return n + ":" + v + ":" + rest.join(",");
		}
		var out = run(track({ v: 7, big: new Array(1024) }), "x", "y");
	`)
	for {
		ran, err := cx.RunJobs()
		if err != nil {
			t.Fatalf("RunJobs: %v", err)
		}
		if !ran {
			break
		}
	}

	waitForWeakNil(t, deadParam, "dead parameter across await in async function with rest parameter")

	evalHelperTestScript(t, cx, "rest-await2.js", `
		var got = "";
		out.then(v => { got = v; });
		resolveP("ok");
	`)
	for {
		ran, err := cx.RunJobs()
		if err != nil {
			t.Fatalf("RunJobs: %v", err)
		}
		if !ran {
			break
		}
	}
	evalHelperTestScript(t, cx, "rest-await3.js", `
		if (got !== "7:ok:x,y") throw new Error("unexpected result: " + got);
	`)
}

func TestSuspendedGeneratorReleasesClosedUpvalsAndExitedWithScope(t *testing.T) {
	cx := newTestContext(t)
	var tracked []weak.Pointer[heap.Object]
	cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
		if len(args) > 0 && args[0].IsObject() {
			tracked = append(tracked, weak.Make(args[0].Object()))
		}
		return args[0]
	}), heap.FlagsData)

	evalHelperTestScript(t, cx, "with-and-upvals.js", `
		function* gen() {
			{
				let scopeObj = track({ prop: 42 });
				let acc = 0;
				with (scopeObj) {
					acc += prop;
				}
				for (let i = 0; i < 80; i++) {
					let payload = track({ n: i });
					let fn = () => payload.n;
					acc += fn();
				}
				yield acc;
			}
			yield "still-suspended";
			return "done";
		}
		var g = gen();
		var first = g.next();
		if (first.value !== 42 + (79 * 80) / 2) throw new Error("unexpected first yield: " + first.value);
		var second = g.next();
		if (second.value !== "still-suspended") throw new Error("unexpected second yield: " + second.value);
	`)

	waitForAllWeakNil(t, tracked, "exited with-scope object and closed loop upvalues across yield")

	evalHelperTestScript(t, cx, "with-and-upvals2.js", `
		var end = g.next();
		if (!end.done || end.value !== "done") throw new Error("unexpected completion");
	`)
}

func TestCoroutineCompletionReleasesState(t *testing.T) {
	cases := []struct {
		name   string
		finish string
	}{
		{
			name:   "NormalReturn",
			finish: `{ const r = g.next(); if (!r.done) throw new Error("expected done"); }`,
		},
		{
			name:   "MethodReturn",
			finish: `{ const r = g.return("early"); if (!r.done || r.value !== "early") throw new Error("expected early return"); }`,
		},
		{
			name:   "MethodThrow",
			finish: `{ let threw = false; try { g.throw(new Error("boom")); } catch { threw = true; } if (!threw) throw new Error("expected throw"); }`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			var tracked []weak.Pointer[heap.Object]
			cx.Define(cx.GlobalObject().Object(), cx.Intern("track"), cx.NewFunction("track", func(_ *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
				if len(args) > 0 && args[0].IsObject() {
					tracked = append(tracked, weak.Make(args[0].Object()))
				}
				return args[0]
			}), heap.FlagsData)

			evalHelperTestScript(t, cx, "gen-complete.js", `
				function* gen(p) {
					let live = track({ big: new Array(256) });
					let held = () => live.big.length;
					yield held();
					return p;
				}
				var g = gen(track({ arg: 1 }));
				if (g.next().value !== 256) throw new Error("unexpected yield");
			`)
			evalHelperTestScript(t, cx, "gen-complete-finish.js", tc.finish)

			waitForAllWeakNil(t, tracked, "completed generator state after "+tc.name)
			evalHelperTestScript(t, cx, "gen-complete-keep.js", `if (g.next().done !== true) throw new Error("generator should stay completed");`)
		})
	}
}

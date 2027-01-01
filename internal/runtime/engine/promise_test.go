// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func TestReusedResolvingFunctionsReleaseCombinatorStorage(t *testing.T) {
	cx := newTestContext(t)
	reject := evalHelperTestScript(t, cx, "pair.js", `
		const pair = Promise.withResolvers(), handlers = [];
		function C(executor) {
			executor(pair.resolve, pair.reject);
			return pair.promise;
		}
		C.resolve = x => x;
		function watch(n) {
			for (let i = 0; i < n; i++)
				Promise.all.call(C, [{then(resolve) { handlers.push(resolve); }}]);
		}
		watch(128);
		pair.reject
	`)
	// Fill the current allocation so the next watch compacts it. Keep the
	// first hook and one entry of the slice live through collection.
	free, peak := engine.CombinatorStorage(reject)
	evalHelperTestScript(t, cx, "drop.js", fmt.Sprintf("watch(%d); handlers.length = 2", free))
	runtime.GC()
	runtime.GC()
	evalHelperTestScript(t, cx, "watch.js", "watch(1)")
	runtime.GC()
	if peak.Value() != nil {
		t.Error("reused resolving pair retained the peak combinator array")
	}
	runtime.KeepAlive(reject)
}

func TestReusedResolvingFunctionsNoShadingDeadFirstCombinator(t *testing.T) {
	cx := newTestContext(t)
	evalHelperTestScript(t, cx, "setup.js", `
		const pair = Promise.withResolvers();
		function SharedP(executor) {
			executor(pair.resolve, pair.reject);
			return pair.promise;
		}
		SharedP.resolve = x => x;
		function makeSentinel() {
			const sentinel = {};
			Promise.all.call(SharedP, [
				{ then(resolve) { resolve(sentinel); } },
				{ then() {} },
			]);
			return sentinel;
		}
		const pending = { then() {} };
		function hammer(n) {
			for (let i = 0; i < n; i++) {
				Promise.all.call(SharedP, [pending]);
			}
		}
	`)

	var deadRef weak.Pointer[heap.Object]
	func() {
		sentinel := evalHelperTestScript(t, cx, "sentinel.js", "makeSentinel()")
		deadRef = weak.Make(sentinel.Object())
	}()

	var cycles atomic.Int32
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Go(func() {
		for !stop.Load() {
			runtime.GC()
			cycles.Add(1)
			runtime.Gosched()
		}
	})

	for cycles.Load() < 4 {
		evalHelperTestScript(t, cx, "hammer.js", "hammer(64)")
		runtime.Gosched()
	}
	stop.Store(true)
	wg.Wait()

	if deadRef.Value() != nil {
		t.Error("dead first combinator sentinel was shaded by repeated Promise.all.call(SharedP, ...)")
	}
}

func TestDeferredRejectionsReleaseTailStorage(t *testing.T) {
	cx := newTestContext(t)
	cx.DeferUnhandledRejections()
	evalHelperTestScript(t, cx, "reject.js", `
		const pending = Array.from({length: 2048}, (_, i) => Promise.reject(i))
	`)
	peak := engine.RejectionStorage(cx)
	evalHelperTestScript(t, cx, "handle.js", `
		while (pending.length > 1) pending.pop().catch(() => {});
	`)
	runtime.GC()
	if peak.Value() != nil {
		t.Error("tail removals retained the peak rejection array")
	}
	if v, ok := cx.TakeUnhandledRejection(); !ok || v.Number() != 0 {
		t.Error("the first rejection was lost")
	}
}

func TestPromiseCombinatorDetachesPendingReactions(t *testing.T) {
	cx := newTestContext(t)
	p := evalHelperTestScript(t, cx, "race.js", `
		const pending = Promise.withResolvers(), winner = Promise.withResolvers();
		for (let i = 0; i < 64; i++) {
			Promise.race([pending.promise, winner.promise]);
		}
		pending.promise
	`)
	runtime.GC()
	evalHelperTestScript(t, cx, "winner.js", "winner.resolve(1)")
	if n, capacity, _ := engine.PromiseReactionStorage(p); n != 0 || capacity != 0 {
		t.Errorf("pending reaction storage has len=%d cap=%d, want both zero", n, capacity)
	}
	cx.DeferUnhandledRejections()
	evalHelperTestScript(t, cx, "late.js", "pending.reject(1)")
	if _, ok := cx.TakeUnhandledRejection(); ok {
		t.Error("detached input lost its handled status")
	}
}

func TestNonIntrinsicPromiseCapabilityReleasesReturnedPromise(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "ThenSpecies",
			src: `
				var pending = Promise.withResolvers();
				var settled = [];
				function C(exec) {
					exec(v => settled.push("resolve:" + v), r => settled.push("reject:" + r));
					return {};
				}
				var base = pending.promise;
				base.constructor = { [Symbol.species]: C };
				var target = base.then(x => x + 1);
				globalThis.resolvePending = () => pending.resolve(41);
				target
			`,
		},
		{
			name: "Combinator",
			src: `
				var pending = Promise.withResolvers();
				var settled = [];
				function C(exec) {
					exec(v => settled.push("resolve:" + v), r => settled.push("reject:" + r));
					return {};
				}
				C.resolve = x => x;
				var target = Promise.all.call(C, [pending.promise]);
				globalThis.resolvePending = () => pending.resolve(42);
				target
			`,
		},
		{
			name: "PromiseResolve",
			src: `
				var pending = Promise.withResolvers();
				var settled = [];
				function C(exec) {
					exec(v => settled.push("resolve:" + v), r => settled.push("reject:" + r));
					return {};
				}
				var target = Promise.resolve.call(C, pending.promise);
				globalThis.resolvePending = () => pending.resolve(42);
				target
			`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			var wp weak.Pointer[heap.Object]
			func() {
				v := evalHelperTestScript(t, cx, "target.js", tc.src)
				wp = weak.Make(v.Object())
				evalHelperTestScript(t, cx, "drop.js", "target = null")
			}()
			for range 10 {
				runtime.GC()
				if wp.Value() == nil {
					break
				}
			}
			if wp.Value() != nil {
				t.Errorf("%s: non-intrinsic capability promise was retained while reaction was pending", tc.name)
			}
			evalHelperTestScript(t, cx, "settle.js", "resolvePending()")
			for {
				ran, err := cx.RunJobs()
				if err != nil {
					t.Fatal(err)
				}
				if !ran {
					break
				}
			}
			got := string(cx.ToString(evalHelperTestScript(t, cx, "check.js", "settled.join(',')")))
			if got == "" {
				t.Errorf("%s: settling pending promise did not invoke capability resolve function", tc.name)
			}
		})
	}
}

func TestPromiseAllSettledDetachesPendingReactions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  string
		settle string
	}{
		{
			name: "AllSettledSharedResolveOnly",
			setup: `
				const pending = Promise.withResolvers(), pair = Promise.withResolvers();
				function C(exec) {
					exec(pair.resolve, () => {});
					return pair.promise;
				}
				C.resolve = x => x;
				for (let i = 0; i < 32; i++) {
					Promise.allSettled.call(C, [pending.promise]);
				}
				pending.promise
			`,
			settle: "pair.resolve(1)",
		},
		{
			name: "AllSettledCustomAbruptIteration",
			setup: `
				const pending = Promise.withResolvers();
				function C(exec) {
					exec(() => {}, () => {});
					return {};
				}
				C.resolve = x => x;
				for (let i = 0; i < 32; i++) {
					Promise.allSettled.call(C, {
						[Symbol.iterator]() {
							let step = 0;
							return {
								next() {
									if (step++ === 0) return { value: pending.promise, done: false };
									throw new Error("boom");
								}
							};
						}
					});
				}
				pending.promise
			`,
			settle: "",
		},
		{
			name: "AllSettledKeyedSharedResolveOnly",
			setup: `
				const pending = Promise.withResolvers(), pair = Promise.withResolvers();
				function C(exec) {
					exec(pair.resolve, () => {});
					return pair.promise;
				}
				C.resolve = x => x;
				for (let i = 0; i < 32; i++) {
					Promise.allSettledKeyed.call(C, { a: pending.promise });
				}
				pending.promise
			`,
			settle: "pair.resolve(1)",
		},
		{
			name: "AllSettledKeyedCustomAbruptGet",
			setup: `
				const pending = Promise.withResolvers();
				function C(exec) {
					exec(() => {}, () => {});
					return {};
				}
				C.resolve = x => x;
				const input = {
					a: pending.promise,
					get b() { throw new Error("boom"); }
				};
				for (let i = 0; i < 32; i++) {
					Promise.allSettledKeyed.call(C, input);
				}
				pending.promise
			`,
			settle: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			p := evalHelperTestScript(t, cx, "setup.js", tc.setup)
			runtime.GC()
			if tc.settle != "" {
				evalHelperTestScript(t, cx, "settle.js", tc.settle)
			}
			if n, capacity, _ := engine.PromiseReactionStorage(p); n != 0 || capacity != 0 {
				t.Errorf("%s: pending reaction storage has len=%d cap=%d, want both zero", tc.name, n, capacity)
			}
			cx.DeferUnhandledRejections()
			evalHelperTestScript(t, cx, "late.js", "pending.reject(1)")
			if _, ok := cx.TakeUnhandledRejection(); ok {
				t.Errorf("%s: detached input lost its handled status", tc.name)
			}
		})
	}
}

func TestCrossRealmPromiseCombinatorDetachesPendingReactions(t *testing.T) {
	cx := newTestContext(t)
	other := cx.CreateRealm(builtin.Install)
	otherPromiseCtor := other.Intrinsic(heap.IntrinsicPromise)
	var otherPending, otherWinner, otherResolveWinner heap.Value
	other.Run(func() {
		otherPending = evalHelperTestScript(t, other, "other-pending.js", `
			var op = Promise.withResolvers();
			globalThis.rejectPending = () => op.reject(1);
			op.promise
		`)
		otherWinner = evalHelperTestScript(t, other, "other-winner.js", `
			var ow = Promise.withResolvers();
			globalThis.resolveWinner = () => ow.resolve(1);
			ow.promise
		`)
		otherResolveWinner = other.Get(other.GlobalObject().Object(), heap.NamedKey(other.Intern("resolveWinner")))
	})

	g := cx.GlobalObject().Object()
	cx.Define(g, cx.Intern("OtherPromise"), heap.ObjectValue(otherPromiseCtor), heap.FlagsData)
	cx.Define(g, cx.Intern("otherPending"), otherPending, heap.FlagsData)
	cx.Define(g, cx.Intern("otherWinner"), otherWinner, heap.FlagsData)
	cx.Define(g, cx.Intern("resolveOtherWinner"), otherResolveWinner, heap.FlagsData)

	evalHelperTestScript(t, cx, "race-cross-realm.js", `
		for (let i = 0; i < 32; i++) {
			Promise.race.call(OtherPromise, [otherPending, otherWinner]);
		}
	`)
	runtime.GC()
	evalHelperTestScript(t, cx, "win.js", "resolveOtherWinner()")

	if n, capacity, _ := engine.PromiseReactionStorage(otherPending); n != 0 || capacity != 0 {
		t.Errorf("cross-realm pending reaction storage has len=%d cap=%d, want both zero", n, capacity)
	}
	cx.DeferUnhandledRejections()
	other.Run(func() {
		evalHelperTestScript(t, other, "reject-other.js", "rejectPending()")
	})
	if _, ok := cx.TakeUnhandledRejection(); ok {
		t.Error("cross-realm detached input lost its handled status")
	}

	// Verify custom Symbol.species on a cross-realm promise is still observed.
	got := evalHelperTestScript(t, cx, "species-check.js", `
		let speciesCalled = false;
		otherPending.constructor = {
			[Symbol.species]: function(exec) {
				speciesCalled = true;
				return new OtherPromise(exec);
			}
		};
		function C(exec) { return new OtherPromise(exec); }
		C.resolve = x => x;
		Promise.race.call(C, [otherPending]);
		speciesCalled ? 1 : 0
	`)
	if got.Number() != 1 {
		t.Error("cross-realm promise custom Symbol.species was not invoked")
	}
}

func TestPromiseAllSettledCustomResolveAndCrossRealmDerived(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup string
	}{
		{
			name: "AllSettledPendingThrow",
			setup: `
				const d = Promise.withResolvers();
				function C(exec) {
					exec(() => { throw new Error("boom"); }, () => {});
					return {};
				}
				C.resolve = x => x;
				Promise.allSettled.call(C, [d.promise]);
				d.resolve(1);
			`,
		},
		{
			name: "AllSettledKeyedPendingThrow",
			setup: `
				const d = Promise.withResolvers();
				function C(exec) {
					exec(() => { throw new Error("boom"); }, () => {});
					return {};
				}
				C.resolve = x => x;
				Promise.allSettledKeyed.call(C, { a: d.promise });
				d.reject(1);
			`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			var rejectedPromise heap.Value
			cx.SetHostUnhandledRejection(func(_ *engine.ExecutionContext, p, _ heap.Value) {
				rejectedPromise = p
			})
			evalHelperTestScript(t, cx, tc.name+".js", tc.setup)
			if !rejectedPromise.IsObject() {
				t.Fatalf("%s: expected unhandled rejection from custom resolve throw", tc.name)
			}
			if got, want := cx.ProtoOf(rejectedPromise.Object()), cx.Intrinsic(heap.IntrinsicPromisePrototype); got != want {
				t.Errorf("%s: derived promise prototype = %v, want caller Promise.prototype", tc.name, got)
			}
		})
	}

	for _, settled := range []bool{false, true} {
		name := "CrossRealmSpeciesPending"
		if settled {
			name = "CrossRealmSpeciesSettled"
		}
		t.Run(name, func(t *testing.T) {
			cx := newTestContext(t)
			other := cx.CreateRealm(builtin.Install)
			g := cx.GlobalObject().Object()
			cx.Define(g, cx.Intern("OtherPromise"), heap.ObjectValue(other.Intrinsic(heap.IntrinsicPromise)), heap.FlagsData)
			var rejectedPromise heap.Value
			cx.SetHostUnhandledRejection(func(_ *engine.ExecutionContext, p, _ heap.Value) {
				rejectedPromise = p
			})
			src := `
				const d = Promise.withResolvers();
				d.promise.constructor = { [Symbol.species]: OtherPromise };
				function C(exec) {
					exec(() => { throw new Error("boom"); }, () => {});
					return {};
				}
				C.resolve = x => x;
				Promise.allSettled.call(C, [d.promise]);
				d.resolve(1);
			`
			if settled {
				src = `
					const p = Promise.resolve(1);
					p.constructor = { [Symbol.species]: OtherPromise };
					function C(exec) {
						exec(() => { throw new Error("boom"); }, () => {});
						return {};
					}
					C.resolve = x => x;
					Promise.allSettled.call(C, [p]);
				`
			}
			evalHelperTestScript(t, cx, name+".js", src)
			if !rejectedPromise.IsObject() {
				t.Fatalf("%s: expected unhandled rejection on derived promise", name)
			}
			if got, want := cx.ProtoOf(rejectedPromise.Object()), other.Intrinsic(heap.IntrinsicPromisePrototype); got != want {
				t.Errorf("%s: derived promise prototype = %v, want OtherPromise.prototype (%v)", name, got, want)
			}
		})
	}
}

func TestRejectionTrackerResetDropsOversizedSlice(t *testing.T) {
	gotLen, gotCap, limit := engine.RejectionTrackerResetCapForTest(1024)
	if gotLen != 0 {
		t.Errorf("len after reset = %d, want 0", gotLen)
	}
	if gotCap > limit {
		t.Errorf("cap after reset = %d, want <= %d", gotCap, limit)
	}
}

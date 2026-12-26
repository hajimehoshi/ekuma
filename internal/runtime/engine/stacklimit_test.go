// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

func TestMaxStackSlotsLimit(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	engine.SetMaxStackSlots(cx, 1024)

	v, err := runScript(cx, "stacklimit.js", `
		var caught = null;
		function f(n) {
			var a = 1, b = 2, c = 3, d = 4;
			if (n <= 0) return a + b + c + d;
			return f(n - 1);
		}
		try {
			f(500);
		} catch (e) {
			caught = e;
		}
		caught;
	`)
	if err != nil {
		t.Fatalf("runScript: %v", err)
	}
	if !v.IsObject() {
		t.Fatalf("caught = %v, want RangeError object", v)
	}
	if got, want := cx.ProtoOf(v.Object()), cx.Intrinsic(engine.ErrorPrototypeIntrinsic(engine.ErrorKindRange)); got != want {
		t.Errorf("caught prototype = %v, want RangeError.prototype", got)
	}

	stackLen, stackHigh := engine.StackState(cx)
	if stackHigh > stackLen {
		t.Errorf("stackHigh (%d) > stackLen (%d)", stackHigh, stackLen)
	}
	if stackLen > 1024 {
		t.Errorf("stackLen (%d) > maxStackSlots (1024)", stackLen)
	}

	// Verify the VM remains usable after hitting the value-stack ceiling.
	v, err = runScript(cx, "recover.js", `f(5)`)
	if err != nil {
		t.Fatalf("subsequent runScript: %v", err)
	}
	if !v.IsNumber() || v.Number() != 10 {
		t.Errorf("f(5) = %v, want 10", v)
	}
}

func TestMaxStackSlotsIgnoresOversizedIdleStack(t *testing.T) {
	// Populate the idle stack pool with a default-sized (initialStackSize) stack.
	warm, _ := engine.NewExecutionContext(nil)
	if _, err := runScript(warm, "warm.js", `1 + 1`); err != nil {
		t.Fatalf("warm runScript: %v", err)
	}

	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	engine.SetMaxStackSlots(cx, 1024)

	// 1100 arguments exceeds maxStackSlots (1024) but fits inside initialStackSize (2048).
	v, err := runScript(cx, "limit.js", `
		function noop() {}
		var caught = "no-throw";
		try {
			noop.apply(null, new Array(1100));
		} catch (e) {
			caught = e instanceof RangeError ? "ok" : "other";
		}
		caught;
	`)
	if err != nil {
		t.Fatalf("runScript: %v", err)
	}
	if !v.IsString() {
		t.Errorf("got non-string %v, want \"ok\"", v)
	} else if got := v.String(); got != "ok" {
		t.Errorf("got %q, want \"ok\"", got)
	}
	if stackLen, _ := engine.StackState(cx); stackLen > 1024 {
		t.Errorf("stackLen (%d) > maxStackSlots (1024)", stackLen)
	}
}

func TestOversizedStackReleasedOnExit(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	v, err := runScript(cx, "release.js", `
		function f(n) {
			var a0 = 0, a1 = 1, a2 = 2, a3 = 3, a4 = 4, a5 = 5, a6 = 6, a7 = 7;
			var a8 = 8, a9 = 9, a10 = 10, a11 = 11, a12 = 12, a13 = 13, a14 = 14, a15 = 15;
			if (n <= 0) return a0 + a15;
			return f(n - 1) + a1;
		}
		f(4000);
	`)
	if err != nil {
		t.Fatalf("runScript: %v", err)
	}
	if !v.IsNumber() || v.Number() != 4015 {
		t.Errorf("f(4000) = %v, want 4015", v)
	}
	stackLen, stackHigh := engine.StackState(cx)
	if stackLen >= 1<<16 || stackHigh != 0 {
		t.Errorf("after exit: stackLen=%d stackHigh=%d, want < 65536 and 0", stackLen, stackHigh)
	}
}

func TestStackGrowthRangeErrorCatchRouting(t *testing.T) {
	// Each case completes an earlier try/catch, then triggers stack growth at
	// the limit inside a second try/catch (or in tail position with a caller
	// try/catch). A stale fr.pc would misroute RangeError into the exited first
	// catch or miss the enclosing second catch.
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "ApplyFwd",
			src: `
				function noop() {}
				function f() {
					var log = [];
					try { noop(); } catch (e) { log.push("wrong"); }
					try {
						noop.apply(null, arguments);
						log.push("no-throw");
					} catch (e) {
						log.push(e instanceof RangeError ? "ok" : "other");
					}
					return log.join(",");
				}
				var args = new Array(900);
				f.apply(null, args);
			`,
		},
		{
			name: "CallFwd",
			src: `
				function noop() {}
				function f() {
					var log = [];
					try { noop(); } catch (e) { log.push("wrong"); }
					try {
						noop(...arguments);
						log.push("no-throw");
					} catch (e) {
						log.push(e instanceof RangeError ? "ok" : "other");
					}
					return log.join(",");
				}
				var args = new Array(900);
				f.apply(null, args);
			`,
		},
		{
			name: "TailApplyFwd",
			src: `
				"use strict";
				function noop() {}
				var log = [];
				function f() {
					try { noop(); } catch (e) { log.push("wrong"); }
					return noop.apply(null, arguments);
				}
				var args = new Array(900);
				try {
					f.apply(null, args);
					log.push("no-throw");
				} catch (e) {
					log.push(e instanceof RangeError ? "ok" : "other");
				}
				log.join(",");
			`,
		},
		{
			name: "TailCallFwd",
			src: `
				"use strict";
				function noop() {}
				var log = [];
				function f() {
					try { noop(); } catch (e) { log.push("wrong"); }
					return noop(...arguments);
				}
				var args = new Array(900);
				try {
					f.apply(null, args);
					log.push("no-throw");
				} catch (e) {
					log.push(e instanceof RangeError ? "ok" : "other");
				}
				log.join(",");
			`,
		},
		{
			name: "CacheSetter",
			src: `
				function noop() {}
				var obj = { set x(v) {} };
				var log = [];
				function trigger() {
					try { noop(); } catch (e) { log.push("wrong"); }
					try {
						obj.x = 1;
						return false;
					} catch (e) {
						log.push(e instanceof RangeError ? "ok" : "other");
						return true;
					}
				}
				// Warm CacheSetter first.
				trigger();
				// Pad the stack in steps of 1 extra argument until obj.x = 1 hits the ceiling.
				function pad(n) {
					if (n > 0) {
						var args = new Array(n);
						return (function() { return trigger(); }).apply(null, args);
					}
					return trigger();
				}
				for (var k = 700; k < 1024; k++) {
					try {
						if (pad(k)) break;
					} catch (e) {}
				}
				log.join(",");
			`,
		},
		{
			name: "SuperSpread",
			src: `
				function noop() {}
				class Base {
					constructor() {}
				}
				var log = [];
				class Derived extends Base {
					constructor() {
						try { noop(); } catch (e) { log.push("wrong"); }
						try {
							super(...arguments);
							log.push("no-throw");
						} catch (e) {
							log.push(e instanceof RangeError ? "ok" : "other");
						}
						return {};
					}
				}
				var args = new Array(900);
				Reflect.construct(Derived, args);
				log.join(",");
			`,
		},
		{
			name: "GeneratorCall",
			src: `
				function noop() {}
				function* g() {
					var log = [];
					try { noop(); } catch (e) { log.push("wrong"); }
					try {
						noop(
							0, 1, 2, 3, 4, 5, 6, 7, 8, 9,
							0, 1, 2, 3, 4, 5, 6, 7, 8, 9,
							0, 1, 2, 3, 4, 5, 6, 7, 8, 9,
							0, 1, 2, 3, 4, 5, 6, 7, 8, 9
						);
						log.push("no-throw");
					} catch (e) {
						log.push(e instanceof RangeError ? "ok" : "other");
					}
					return log.join(",");
				}
				function pad(n) {
					var a0 = 0, a1 = 1, a2 = 2, a3 = 3, a4 = 4, a5 = 5, a6 = 6, a7 = 7;
					if (n <= 0) return g().next().value;
					try {
						var r = pad(n - 1);
						if (r === "ok") return r;
					} catch (e) {
						return g().next().value;
					}
					return a0 + a7;
				}
				pad(500);
			`,
		},
		{
			name: "GeneratorNew",
			src: `
				function noop() {}
				function Ctor() {}
				function* g() {
					var log = [];
					try { noop(); } catch (e) { log.push("wrong"); }
					try {
						new Ctor(
							0, 1, 2, 3, 4, 5, 6, 7, 8, 9,
							0, 1, 2, 3, 4, 5, 6, 7, 8, 9,
							0, 1, 2, 3, 4, 5, 6, 7, 8, 9,
							0, 1, 2, 3, 4, 5, 6, 7, 8, 9
						);
						log.push("no-throw");
					} catch (e) {
						log.push(e instanceof RangeError ? "ok" : "other");
					}
					return log.join(",");
				}
				function pad(n) {
					var a0 = 0, a1 = 1, a2 = 2, a3 = 3, a4 = 4, a5 = 5, a6 = 6, a7 = 7;
					if (n <= 0) return g().next().value;
					try {
						var r = pad(n - 1);
						if (r === "ok") return r;
					} catch (e) {
						return g().next().value;
					}
					return a0 + a7;
				}
				pad(500);
			`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			engine.SetMaxStackSlots(cx, 1024)
			v, err := runScript(cx, tc.name+".js", tc.src)
			if err != nil {
				t.Fatalf("runScript: %v", err)
			}
			if !v.IsString() {
				t.Errorf("got non-string %v, want \"ok\"", v)
			} else if got := v.String(); got != "ok" {
				t.Errorf("got %q, want \"ok\"", got)
			}
		})
	}
}

func TestStrictTailCallStackOverflowRealm(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "FunctionPrototypeApplyPlainArray",
			src: `
				"use strict";
				function target() {}
				function f() { return otherApply.call(target, null, bigArray); }
				try { f(); "no-throw"; } catch (e) { e instanceof OtherRangeError ? "ok" : "wrong-realm"; }
			`,
		},
		{
			name: "FunctionPrototypeApplyTypedArray",
			src: `
				"use strict";
				function target() {}
				function f() { return otherApply.call(target, null, bigTyped); }
				try { f(); "no-throw"; } catch (e) { e instanceof OtherRangeError ? "ok" : "wrong-realm"; }
			`,
		},
		{
			name: "ReflectApplyPlainArray",
			src: `
				"use strict";
				function target() {}
				function f() { return otherReflectApply(target, null, bigArray); }
				try { f(); "no-throw"; } catch (e) { e instanceof OtherRangeError ? "ok" : "wrong-realm"; }
			`,
		},
		{
			name: "ReflectApplyTypedArray",
			src: `
				"use strict";
				function target() {}
				function f() { return otherReflectApply(target, null, bigTyped); }
				try { f(); "no-throw"; } catch (e) { e instanceof OtherRangeError ? "ok" : "wrong-realm"; }
			`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			other := cx.CreateRealm(builtin.Install)
			engine.SetMaxStackSlots(cx, 1024)

			g := cx.GlobalObject().Object()
			cx.Define(g, cx.Intern("otherApply"), heap.ObjectValue(other.Intrinsic(heap.IntrinsicFunctionPrototypeApply)), heap.FlagsData)
			cx.Define(g, cx.Intern("otherReflectApply"), heap.ObjectValue(other.Intrinsic(heap.IntrinsicReflectApply)), heap.FlagsData)
			var otherRangeError heap.Value
			other.Run(func() {
				otherRangeError = other.Get(other.GlobalObject().Object(), heap.NamedKey(other.Intern("RangeError")))
			})
			cx.Define(g, cx.Intern("OtherRangeError"), otherRangeError, heap.FlagsData)

			if _, err := runScript(cx, "setup.js", `
				var bigArray = new Array(1100);
				var bigTyped = new Int32Array(1100);
			`); err != nil {
				t.Fatalf("setup runScript: %v", err)
			}

			v, err := runScript(cx, tc.name+".js", tc.src)
			if err != nil {
				t.Fatalf("runScript: %v", err)
			}
			if !v.IsString() || v.String() != "ok" {
				t.Errorf("%s: got %v, want \"ok\"", tc.name, v)
			}
		})
	}
}

func TestLargeStackGrowthUsesQuarterFactor(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	for _, step := range []struct {
		need int
		want int
	}{
		{
			need: 1,
			want: 2048,
		},
		{
			need: 2048,
			want: 4096,
		},
		{
			need: 4096,
			want: 8192,
		},
		{
			need: 8192,
			want: 16384,
		},
		{
			need: 16384,
			want: 32768,
		},
		{
			need: 32768,
			want: 65536,
		},
		// At or above maxIdleStack (65536), growth uses 1.25x.
		{
			need: 65536,
			want: 81920,
		},
		{
			need: 81920,
			want: 102400,
		},
	} {
		engine.EnsureStackForTest(cx, step.need)
		if got := engine.StackSize(cx); got != step.want {
			t.Errorf("EnsureStackForTest(%d) => stack size %d, want %d", step.need, got, step.want)
		}
	}

	// Verify growStack charges allocation debt before allocating.
	cx, _ = engine.NewExecutionContext(nil)
	engine.EnsureStackForTest(cx, 1)
	poller := engine.PollerOf(cx)
	heap.PollerResetAllocDebt(poller)
	heap.PollerChargeAlloc(poller, poll.Interval-1)
	cause := errors.New("stack-growth-interrupt")
	cx.Interrupt(cause)
	gotErr := catchInterrupt(func() {
		engine.EnsureStackForTest(cx, 2048)
	})
	if !errors.Is(gotErr, cause) {
		t.Errorf("growStack interrupt error = %v, want %v", gotErr, cause)
	}
}

func TestTakeValueScratchChargesAllocDebt(t *testing.T) {
	t.Run("PoolMissChargesAlloc", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		poller := engine.PollerOf(cx)
		heap.PollerResetAllocDebt(poller)
		heap.PollerChargeAlloc(poller, poll.Interval-1)
		cause := errors.New("scratch-miss-interrupt")
		cx.Interrupt(cause)
		gotErr := catchInterrupt(func() {
			cx.TakeValueScratch(64)
		})
		if !errors.Is(gotErr, cause) {
			t.Errorf("pool miss interrupt error = %v, want %v", gotErr, cause)
		}
	})

	t.Run("PoolHitDoesNotCharge", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		buf := cx.TakeValueScratch(512)
		cx.PutValueScratch(buf)
		poller := engine.PollerOf(cx)
		heap.PollerResetAllocDebt(poller)
		heap.PollerChargeAlloc(poller, poll.Interval-1)
		cause := errors.New("scratch-hit-interrupt")
		cx.Interrupt(cause)
		var reused []heap.Value
		gotErr := catchInterrupt(func() {
			reused = cx.TakeValueScratch(256)
		})
		if gotErr != nil {
			t.Errorf("pool hit unexpectedly polled: %v", gotErr)
		}
		if cap(reused) < 512 {
			t.Errorf("reused cap = %d, want >= 512", cap(reused))
		}
	})

	t.Run("ShrinkReallocChargesAlloc", func(t *testing.T) {
		cx, _ := engine.NewExecutionContext(nil)
		buf := cx.TakeValueScratch(1024)
		cx.PutValueScratch(buf)
		poller := engine.PollerOf(cx)
		heap.PollerResetAllocDebt(poller)
		heap.PollerChargeAlloc(poller, poll.Interval-1)
		cause := errors.New("scratch-shrink-interrupt")
		cx.Interrupt(cause)
		gotErr := catchInterrupt(func() {
			cx.TakeValueScratch(128)
		})
		if !errors.Is(gotErr, cause) {
			t.Errorf("shrink realloc interrupt error = %v, want %v", gotErr, cause)
		}
	})
}

func catchInterrupt(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if sig, ok := r.(*heap.InterruptSignal); ok {
				err = sig.Cause
				return
			}
			panic(r)
		}
	}()
	f()
	return nil
}

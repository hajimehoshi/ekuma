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
		Pair.prototype.tag = 7;

		function cons(car, cdr) {
			return new Pair(car, cdr);
		}
		function swapCons(a, b) {
			return new Pair(b, a);
		}
		function emptyPair() {
			return new Pair();
		}

		// Warm and run hot loop.
		for (var i = 0; i < 20; i++) {
			var p = cons(i, i + 1);
			if (!(p instanceof Pair) || p.car !== i || p.cdr !== i + 1 || p.tag !== 7) {
				throw new Error("bad cons result");
			}
			var s = swapCons(10, 20);
			if (s.car !== 20 || s.cdr !== 10) {
				throw new Error("bad swapCons result");
			}
			var m = cons(99);
			if (m.car !== 99 || m.cdr !== undefined) {
				throw new Error("bad missing-arg cons result");
			}
			var e = emptyPair();
			if (e.car !== undefined || e.cdr !== undefined) {
				throw new Error("bad emptyPair result");
			}
		}

		// Calling wrapper with new still returns the inner Pair instance.
		var viaNew = new cons(3, 4);
		if (!(viaNew instanceof Pair) || viaNew.car !== 3 || viaNew.cdr !== 4) {
			throw new Error("new cons failed");
		}

		// Mutating prototype object.
		Pair.prototype = { tag: 42 };
		var p2 = cons(5, 6);
		if (!(p2 instanceof Pair) || p2.tag !== 42) {
			throw new Error("prototype replacement not observed");
		}

		// Reassigned global to a constructor that checks new.target and throws (preserving stack).
		function ThrowingCtor(a, b) {
			if (new.target !== ThrowingCtor) {
				throw new Error("wrong new.target");
			}
			throw new Error("boom from ctor");
		}
		Pair = ThrowingCtor;
		var stack = "";
		try {
			cons(1, 2);
		} catch (err) {
			stack = String(err.stack || "");
		}
		if (stack.indexOf("cons") === -1 || stack.indexOf("ThrowingCtor") === -1) {
			throw new Error("exception stack missing wrapper or ctor: " + stack);
		}

		// Reassigned global to non-constructor throws TypeError with wrapper in stack.
		Pair = 123;
		var typeErrStack = "";
		var isTypeErr = false;
		try {
			cons(1, 2);
		} catch (err) {
			isTypeErr = err instanceof TypeError;
			typeErrStack = String(err.stack || "");
		}
		if (!isTypeErr || typeErrStack.indexOf("cons") === -1) {
			throw new Error("expected TypeError with cons in stack, got: " + typeErrStack);
		}

		({ cons, swapCons, emptyPair });
	`)
	cx.Run(func() {
		for _, name := range []string{"cons", "swapCons", "emptyPair"} {
			fn := heap.ObjectFn(cx.Get(v.Object(), heap.NamedKey(cx.Intern(wtf8.String(name)))).Object()).Code()
			fn.Prepare()
			if fn.SimpleNewWrapper() == nil {
				t.Fatalf("expected %s to have SimpleNewWrapper != nil", name)
			}
		}
	})
}

func TestSimpleNewWrapperStackOverflowDepth(t *testing.T) {
	cx := newDiffContext(t)
	v := evalHelperTestScript(t, cx, "simple_new_wrapper_depth.js", `
		function Pair(a, b) {
			this.a = a;
			this.b = b;
		}
		function cons(a, b) {
			return new Pair(a, b);
		}
		var count = 0;
		function plainCons(a, b) {
			count++;
			return new Pair(a, b);
		}
		for (var i = 0; i < 20; i++) {
			cons(i, i + 1);
			plainCons(i, i + 1);
		}
		function maxDepth(fn) {
			function rec(d) {
				if (d > 0) {
					return rec(d - 1);
				}
				return fn(1, 2);
			}
			var lo = 1, hi = 1;
			for (;;) {
				try {
					rec(hi);
					lo = hi;
					hi *= 2;
				} catch (e) {
					if (!(e instanceof RangeError)) {
						throw e;
					}
					break;
				}
			}
			while (lo + 1 < hi) {
				var mid = (lo + hi) >> 1;
				try {
					rec(mid);
					lo = mid;
				} catch (e) {
					if (!(e instanceof RangeError)) {
						throw e;
					}
					hi = mid;
				}
			}
			return lo;
		}
		var warmDepth = maxDepth(cons);
		var plainDepth = maxDepth(plainCons);
		if (warmDepth !== plainDepth) {
			throw new Error("stack overflow depth mismatch: warm=" + warmDepth + " plain=" + plainDepth);
		}
		({ cons, plainCons });
	`)
	cx.Run(func() {
		consFP := heap.ObjectFn(cx.Get(v.Object(), heap.NamedKey(cx.Intern("cons"))).Object()).Code()
		consFP.Prepare()
		if consFP.SimpleNewWrapper() == nil {
			t.Errorf("expected cons to have SimpleNewWrapper != nil")
		}
		plainFP := heap.ObjectFn(cx.Get(v.Object(), heap.NamedKey(cx.Intern("plainCons"))).Object()).Code()
		plainFP.Prepare()
		if plainFP.SimpleNewWrapper() != nil {
			t.Errorf("expected plainCons to have SimpleNewWrapper == nil")
		}
	})
}

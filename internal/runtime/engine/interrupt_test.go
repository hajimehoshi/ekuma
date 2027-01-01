// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestInterruptWithoutCause(t *testing.T) {
	cx := newTestContext(t)
	cx.Interrupt(nil)
	_, err := runScript(cx, "interrupted", `while (true) {}`)
	interrupted, ok := errors.AsType[*engine.InterruptedError](err)
	if !ok {
		t.Fatalf("got %v, want *engine.InterruptedError", err)
	}
	if interrupted.Cause != nil {
		t.Errorf("got cause %v, want nil", interrupted.Cause)
	}
}

func TestInterruptBetweenNumericStepAndLoopBackedge(t *testing.T) {
	for _, condition := range []string{"++i < 3", "++i < limit", "i-- > 0"} {
		t.Run(condition, func(t *testing.T) {
			cx := newTestContext(t)
			cause := errors.New("stop")
			stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
				cx.Interrupt(cause)
				return heap.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
				t.Fatal(err)
			}
			visitsKey := cx.Intern("visits")
			src := `var visits = 0;
				(function (limit) {
					let i = 1;
					do {
						visits++;
						if (i === 1) stop();
					} while (` + condition + `);
				})(3);`
			if _, err := runScript(cx, "loop", src); !errors.Is(err, cause) {
				t.Errorf("got %v, want %v", err, cause)
			}
			v, ok := heap.DiagnosticDataProperty(cx.GlobalObject().Object(), visitsKey)
			if !ok || !v.IsNumber() || v.Number() != 1 {
				t.Errorf("visits = %v (ok=%v), want 1", v, ok)
			}
		})
	}
}

func TestInterruptOnLongFunctionReturn(t *testing.T) {
	cx := newTestContext(t)
	cause := errors.New("stop")
	stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		cx.Interrupt(cause)
		return heap.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
		t.Fatal(err)
	}
	returnedKey := cx.Intern("returned")
	src := `var returned = 0;
		function f(n) {
			var x = 0;
			if (n === 0) {
				stop();
			} else {
				f(n - 1);
			}
			` + strings.Repeat("x++;", heap.PollReturnCodeLen) + `
			returned++;
		}
		f(3);`
	if _, err := runScript(cx, "return", src); !errors.Is(err, cause) {
		t.Errorf("got %v, want %v", err, cause)
	}
	v, ok := heap.DiagnosticDataProperty(cx.GlobalObject().Object(), returnedKey)
	if !ok || !v.IsNumber() || v.Number() != 1 {
		t.Errorf("returned = %v (ok=%v), want 1", v, ok)
	}
}

func TestInterruptOnExceptionUnwind(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{
			name: "finally",
			body: `function f(n) {
				try {
					if (n === 0) {
						stop();
						throw 1;
					}
					f(n - 1);
				} finally {
					handlers++;
				}
			}`,
		},
		{
			name: "catch",
			body: `function f(n) {
				try {
					if (n === 0) {
						stop();
						throw 1;
					}
					f(n - 1);
				} catch (e) {
					handlers++;
					throw e;
				}
			}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			cause := errors.New("stop")
			stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
				cx.Interrupt(cause)
				return heap.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
				t.Fatal(err)
			}
			handlersKey := cx.Intern("handlers")
			src := `var handlers = 0;` + tc.body + `try { f(3); } catch (e) {}`
			if _, err := runScript(cx, tc.name, src); !errors.Is(err, cause) {
				t.Errorf("got %v, want %v", err, cause)
			}
			v, ok := heap.DiagnosticDataProperty(cx.GlobalObject().Object(), handlersKey)
			if !ok || !v.IsNumber() || v.Number() != 0 {
				t.Errorf("handlers = %v (ok=%v), want 0", v, ok)
			}
		})
	}
}

func TestLongDerivedConstructorDepth(t *testing.T) {
	cx := newTestContext(t)
	src := `class B {}
		class C extends B {
			constructor(n) {
				var x = 0;
				` + strings.Repeat("x++;", heap.PollReturnCodeLen) + `
				if (n > 0) new C(n - 1);
				super();
			}
		}
		new C(600);
		1;`
	v, err := runScript(cx, "derived-depth", src)
	if err != nil {
		t.Fatalf("runScript: %v", err)
	}
	if !v.IsNumber() || v.Number() != 1 {
		t.Errorf("got %v, want 1", v)
	}
}

func TestLocaleComparePollsWithoutIntl(t *testing.T) {
	cx := newTestContext(t)
	if _, err := runScript(cx, "setup", `
		if (typeof Intl !== "undefined") throw new Error("expected default locale comparison");
		const a = "a".repeat(1 << 20), b = a + "b";
		a.length + b.length;
	`); err != nil {
		t.Fatal(err)
	}
	heap.PollerStartPollWatchdog(engine.PollerOf(cx), 0, nil)
	v, err := runScript(cx, "compare", `a.localeCompare(b)`)
	polls, _ := heap.PollerStopPollWatchdog(engine.PollerOf(cx))
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsNumber() || v.Number() >= 0 {
		t.Error("expected a to sort before b")
	}
	if polls < 10 {
		t.Errorf("polls = %d, want >= 10", polls)
	}
}

// TestSearchPollsForLongPattern checks that preparing the search for a long pattern that could
// match inside a surrogate pair polls.
func TestSearchPollsForLongPattern(t *testing.T) {
	cx := newTestContext(t)
	const parts = 4
	// The text is too short for reading it to poll.
	text := cx.NewString("é" + wtf8.String(strings.Repeat("x", 100)))
	// The pattern starts with a lone low surrogate.
	sub := cx.NewString(wtf8.String("\xed\xb0\x80" + strings.Repeat("x", parts*poll.Interval)))
	var polls int
	if got := text.UnitIndexOf(poll.Func(func() { polls++ }), sub, 0); got != -1 {
		t.Errorf("UnitIndexOf = %d, want -1", got)
	}
	// Counting the code units must poll even when the pattern cannot fit.
	if want := 2 * parts; polls < want {
		t.Errorf("got %d polls, want at least %d", polls, want)
	}
}

// TestLongPassesPoll checks that a pass over many properties or elements of one object stops when
// an interruption is pending.
func TestLongPassesPoll(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		pass func(cx *engine.ExecutionContext, o *heap.Object)
	}{
		{
			name: "search for an enumerable property",
			src:  `for (i = 0; i < 1 << 16; i++) Object.defineProperty(o, "p" + i, { value: 0 });`,
			pass: func(cx *engine.ExecutionContext, o *heap.Object) {
				heap.ObjectShape(o).HasEnumerableString()
			},
		},
		{
			name: "search for an element",
			src:  `for (i = 0; i < 1 << 17; i++) o[i] = 0; for (i = 0; i < 1 << 16; i++) delete o[i];`,
			pass: func(cx *engine.ExecutionContext, o *heap.Object) {
				heap.ObjectHasElement(o)
			},
		},
		{
			name: "copy of elements",
			src:  `o.p = 0; for (i = 0; i <= 1 << 20; i++) o[i] = 0;`,
			pass: func(cx *engine.ExecutionContext, o *heap.Object) {
				heap.ObjectTakeDataProperties(cx.NewOrdinaryObject(), o)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			pass := cx.NewFunction("pass", func(cx *engine.ExecutionContext, _ heap.Value, args []heap.Value) heap.Value {
				cx.Interrupt(nil)
				tc.pass(cx, args[0].Object())
				t.Error("the pass ended")
				return heap.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.HostString("pass", engine.PanicOnOverflow), pass); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(cx, "pass", `var i, o = {}; `+tc.src+` pass(o);`); err == nil {
				t.Error("the script was not interrupted")
			}
		})
	}
}

// TestArrayTruncationPolls checks that a store to the length of an array that removes many
// elements stops when an interruption is pending.
func TestArrayTruncationPolls(t *testing.T) {
	cx := newTestContext(t)
	cause := errors.New("stop")
	stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		cx.Interrupt(cause)
		return heap.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
		t.Fatal(err)
	}
	// The elements that remain keep the storage, so that the removed ones are cleared.
	doneKey := cx.Intern("done")
	const src = `var done = false, a = new Array(3 << 20).fill(0); stop(); a.length = 1 << 20; done = true;`
	if _, err := runScript(cx, "truncation", src); !errors.Is(err, cause) {
		t.Errorf("got %v, want %v", err, cause)
	}
	if done, ok := heap.DiagnosticDataProperty(cx.GlobalObject().Object(), doneKey); !ok || heap.ToBoolean(done) {
		t.Errorf("the truncation was not interrupted (done=%v, ok=%v)", done, ok)
	}
}

// TestFunctionRealmPollsOnDeepProxyChain checks that functionRealmOrNil polls for interruptions
// when walking deep Proxy and bound-function chains.
func TestFunctionRealmPollsOnDeepProxyChain(t *testing.T) {
	for _, tc := range []struct {
		name string
		wrap func(cx *engine.ExecutionContext, target *heap.Object) *heap.Object
	}{
		{
			name: "proxy chain",
			wrap: func(cx *engine.ExecutionContext, target *heap.Object) *heap.Object {
				handler := heap.ObjectValue(cx.NewOrdinaryObject())
				return cx.ProxyCreate(heap.ObjectValue(target), handler)
			},
		},
		{
			name: "mixed bound and proxy chain",
			wrap: func(cx *engine.ExecutionContext, target *heap.Object) *heap.Object {
				handler := heap.ObjectValue(cx.NewOrdinaryObject())
				b := cx.BoundFunctionCreate(target, heap.Undefined, nil)
				return cx.ProxyCreate(heap.ObjectValue(b), handler)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			cause := errors.New("stop")
			base := cx.NewFunction("base", func(*engine.ExecutionContext, heap.Value, []heap.Value) heap.Value {
				return heap.Undefined
			}).Object()
			cur := base
			cx.Run(func() {
				for range 2 * poll.Interval {
					cur = tc.wrap(cx, cur)
				}
			})
			probe := cx.NewFunction("probe", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
				cx.Interrupt(cause)
				cx.FunctionRealm(cur)
				t.Error("FunctionRealm finished without noticing interruption")
				return heap.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.HostString("probe", engine.PanicOnOverflow), probe); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(cx, "probe", `probe();`); !errors.Is(err, cause) {
				t.Errorf("got %v, want %v", err, cause)
			}
		})
	}
}

// TestIsConstructorDeepBoundChain checks that IsConstructor runs in O(1) without recursing
// through arbitrarily deep bound chains and preserves constructor status across proxy revocation.
func TestIsConstructorDeepBoundChain(t *testing.T) {
	cx := newTestContext(t)
	ctorVal, err := runScript(cx, "ctor", `(function C() {})`)
	if err != nil {
		t.Fatal(err)
	}
	arrowVal, err := runScript(cx, "arrow", `(() => {})`)
	if err != nil {
		t.Fatal(err)
	}
	const depth = 200_000
	ctor := ctorVal.Object()
	arrow := arrowVal.Object()
	var revokedProxy *heap.Object
	cx.Run(func() {
		for range depth {
			ctor = cx.BoundFunctionCreate(ctor, heap.Undefined, nil)
			arrow = cx.BoundFunctionCreate(arrow, heap.Undefined, nil)
		}
		revokedProxy = cx.ProxyCreate(heap.ObjectValue(ctor), heap.ObjectValue(cx.NewOrdinaryObject()))
		engine.RevokeProxy(revokedProxy)
	})
	if !cx.IsConstructor(ctor) {
		t.Errorf("IsConstructor(deep bound ctor) = false, want true")
	}
	if cx.IsConstructor(arrow) {
		t.Errorf("IsConstructor(deep bound arrow) = true, want false")
	}
	if !cx.IsConstructor(revokedProxy) {
		t.Errorf("IsConstructor(revoked proxy of ctor) = false, want true")
	}
}

// TestIsArrayPollsOnDeepProxyChain checks that Array.isArray / ExecutionContext.IsArray polls for
// interruptions when unwrapping deeply nested Proxy chains.
func TestIsArrayPollsOnDeepProxyChain(t *testing.T) {
	cx := newTestContext(t)
	cause := errors.New("stop")
	var cur *heap.Object
	cx.Run(func() {
		cur = cx.NewArray(nil)
		handler := heap.ObjectValue(cx.NewOrdinaryObject())
		for range 2 * poll.Interval {
			cur = cx.ProxyCreate(heap.ObjectValue(cur), handler)
		}
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.HostString("deepProxy", engine.PanicOnOverflow), heap.ObjectValue(cur)); err != nil {
		t.Fatal(err)
	}
	v, err := runScript(cx, "ok", `Array.isArray(deepProxy)`)
	if err != nil {
		t.Fatalf("Array.isArray(deepProxy) unexpected error: %v", err)
	}
	if !heap.ToBoolean(v) {
		t.Fatalf("Array.isArray(deepProxy) = %v, want true", v)
	}

	probe := cx.NewFunction("probe", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		cx.Interrupt(cause)
		cx.IsArray(heap.ObjectValue(cur))
		t.Error("IsArray finished without noticing interruption")
		return heap.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.HostString("probe", engine.PanicOnOverflow), probe); err != nil {
		t.Fatal(err)
	}
	if _, err := runScript(cx, "probe", `probe();`); !errors.Is(err, cause) {
		t.Errorf("got %v, want %v", err, cause)
	}
}

// TestPrototypeChainWalksPoll checks that property lookup, instanceof, InheritsHasInstance, and
// SetPrototypeOf poll for interruptions on very deep plain-object prototype chains.
func TestPrototypeChainWalksPoll(t *testing.T) {
	setup := func(t *testing.T) (cx *engine.ExecutionContext, leaf, other, fnWithDeepProto, ctor, missingKey *heap.Object) {
		t.Helper()
		cx = newTestContext(t)
		cx.Run(func() {
			cur := cx.NewInstance(nil)
			for range 2 * poll.Interval {
				cur = cx.NewInstance(cur)
			}
			leaf = cur
			other = cx.NewOrdinaryObject()
			missingKey = cx.Intern("missingProp")
			fnWithDeepProto = cx.NewFunction("fn", func(*engine.ExecutionContext, heap.Value, []heap.Value) heap.Value {
				return heap.Undefined
			}).Object()
			heap.SpaceSetProto(engine.SpaceOf(cx), fnWithDeepProto, leaf)
		})
		ctorVal, err := runScript(cx, "ctor", `(Function.prototype.call, function C() {})`)
		if err != nil {
			t.Fatal(err)
		}
		ctor = ctorVal.Object()
		return cx, leaf, other, fnWithDeepProto, ctor, missingKey
	}

	// DiagnosticDataProperty must remain bounded and must not panic with InterruptSignal.
	cx, leaf, _, _, _, missingKey := setup(t)
	cx.Interrupt(errors.New("diag-stop"))
	if _, ok := heap.DiagnosticDataProperty(leaf, missingKey); ok {
		t.Errorf("DiagnosticDataProperty(leaf, missingKey) = true, want false")
	}
	cx.ClearInterrupt()

	for _, tc := range []struct {
		name string
		walk func(cx *engine.ExecutionContext, leaf, other, fnWithDeepProto, ctor, missingKey *heap.Object)
	}{
		{
			name: "RealmPart.Lookup",
			walk: func(cx *engine.ExecutionContext, leaf, _, _, _, missingKey *heap.Object) {
				heap.RealmLookup(engine.RealmPartOf(cx), leaf, missingKey)
			},
		},
		{
			name: "ExecutionContext.Get",
			walk: func(cx *engine.ExecutionContext, leaf, _, _, _, missingKey *heap.Object) {
				cx.Get(leaf, heap.NamedKey(missingKey))
			},
		},
		{
			name: "OrdinaryHasInstance",
			walk: func(cx *engine.ExecutionContext, leaf, _, _, ctor, _ *heap.Object) {
				cx.OrdinaryHasInstance(heap.ObjectValue(ctor), heap.ObjectValue(leaf))
			},
		},
		{
			name: "RealmPart.InheritsHasInstance",
			walk: func(cx *engine.ExecutionContext, _, _, fnWithDeepProto, _, _ *heap.Object) {
				heap.RealmInheritsHasInstance(engine.RealmPartOf(cx), fnWithDeepProto)
			},
		},
		{
			name: "SetPrototypeOf",
			walk: func(cx *engine.ExecutionContext, leaf, other, _, _, _ *heap.Object) {
				cx.SetPrototypeOf(other, leaf)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx, leaf, other, fnWithDeepProto, ctor, missingKey := setup(t)
			cause := errors.New("stop-" + tc.name)
			probe := cx.NewFunction("probe", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
				cx.Interrupt(cause)
				tc.walk(cx, leaf, other, fnWithDeepProto, ctor, missingKey)
				t.Errorf("%s finished without noticing interruption", tc.name)
				return heap.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.HostString("probe", engine.PanicOnOverflow), probe); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(cx, "probe", `probe();`); !errors.Is(err, cause) {
				t.Errorf("got %v, want %v", err, cause)
			}
		})
	}
}

func TestExecutionContextInterruptAndDeferredDiscard(t *testing.T) {
	t.Run("InterruptPoisonsContext", func(t *testing.T) {
		cx := newTestContext(t)
		cause := errors.New("stop")
		stopFn := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			cx.Interrupt(cause)
			return heap.Undefined
		})
		if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stopFn); err != nil {
			t.Fatal(err)
		}
		if _, err := runScript(cx, "loop", `stop(); for (;;) {}`); !errors.Is(err, cause) {
			t.Fatalf("got %v, want %v", err, cause)
		}
		if !cx.Unusable() {
			t.Error("Unusable() = false after interruption, want true")
		}
		var panicked any
		func() {
			defer func() {
				panicked = recover()
			}()
			_, _ = runScript(cx, "reuse", `1 + 1`)
		}()
		if panicked != "ekuma: VM is unusable" {
			t.Errorf("re-entry after interruption: panic = %v, want %q", panicked, "ekuma: VM is unusable")
		}
	})

	t.Run("DeferredDiscardFinalizesOnNormalExit", func(t *testing.T) {
		cx := newTestContext(t)
		live := newTestContext(t)
		notifier := newTestContext(t)
		block := heap.NewSharedDataBlock(nil, 4, -1)

		discardDuringCall := cx.NewFunction("discardDuringCall", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			cx.Discard()
			return heap.Undefined
		})
		if err := cx.HostSet(cx.GlobalObject(), cx.HostString("discardDuringCall", engine.PanicOnOverflow), discardDuringCall); err != nil {
			t.Fatal(err)
		}
		b := cx.NewSharedArrayBufferObject(nil, block)
		ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)
		if _, ok := cx.Wait(ta, 0, 0, math.Inf(1), true); !ok {
			t.Fatal("waitAsync did not register a waiter")
		}
		lb := live.NewSharedArrayBufferObject(nil, block)
		lta := heap.ObjectExtState(live.NewTypedArrayObject(nil, element.Int32, lb, 0, 1)).(*heap.TypedArray)
		if _, ok := live.Wait(lta, 0, 0, math.Inf(1), true); !ok {
			t.Fatal("live waitAsync did not register a waiter")
		}

		// Calling Discard inside a host callback marks cx unusable while Running() is true.
		// When the outermost entry exits, Discard() must be finalized so cx's waiters are
		// unlisted and subsequent entry panics.
		var callPanic any
		func() {
			defer func() {
				callPanic = recover()
			}()
			_, _ = cx.HostCall(discardDuringCall, heap.Undefined, nil)
		}()
		if callPanic != "ekuma: VM is unusable" {
			t.Errorf("HostCall after Discard: panic = %v, want %q", callPanic, "ekuma: VM is unusable")
		}
		nb := heap.ObjectExtState(notifier.NewSharedArrayBufferObject(nil, block)).(*heap.ArrayBuffer)
		if got := notifier.NotifyWaiters(nb, 0, 1); got != 1 {
			t.Errorf("NotifyWaiters = %d, want 1", got)
		}
		if ran, err := live.RunJobs(); !ran || err != nil {
			t.Errorf("live.RunJobs() = %v, %v, want true, nil", ran, err)
		}
		var panicked any
		func() {
			defer func() {
				panicked = recover()
			}()
			_, _ = runScript(cx, "reuse", `1`)
		}()
		if panicked != "ekuma: VM is unusable" {
			t.Errorf("re-entry after deferred Discard: panic = %v, want %q", panicked, "ekuma: VM is unusable")
		}
	})

	t.Run("DiscardWakesAwaitJobs", func(t *testing.T) {
		cx := newTestContext(t)
		block := heap.NewSharedDataBlock(nil, 4, -1)
		b := cx.NewSharedArrayBufferObject(nil, block)
		ta := heap.ObjectExtState(cx.NewTypedArrayObject(nil, element.Int32, b, 0, 1)).(*heap.TypedArray)
		if _, ok := cx.Wait(ta, 0, 0, math.Inf(1), true); !ok {
			t.Fatal("waitAsync did not register a waiter")
		}
		done := make(chan any, 1)
		go func() {
			defer func() {
				done <- recover()
			}()
			_, _ = cx.AwaitJobs()
		}()
		engine.WaitForSyncSuspend(cx)
		cx.Discard()
		select {
		case got := <-done:
			if got != "ekuma: VM is unusable" {
				t.Errorf("AwaitJobs after Discard: panic = %v, want %q", got, "ekuma: VM is unusable")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("AwaitJobs did not wake after Discard")
		}
	})
}

func TestRegExpBacktrackStackLimit(t *testing.T) {
	cx := newTestContext(t)
	heap.SpaceRegExpMatcher(engine.SpaceOf(cx)).MaxStack = 64
	v, err := runScript(cx, "overflow", `
		var caught = false;
		try {
			/^(a|b)*$/.exec("ab".repeat(50) + "c");
		} catch (e) {
			caught = e instanceof RangeError;
		}
		caught && /^(a|b)*$/.test("ab");
	`)
	if err != nil {
		t.Fatalf("runScript: %v", err)
	}
	if !heap.ToBoolean(v) {
		t.Errorf("got %v, want true", v)
	}
}

func TestRegExpBacktrackStackLimitKernels(t *testing.T) {
	cx := newTestContext(t)
	heap.SpaceRegExpMatcher(engine.SpaceOf(cx)).MaxStack = 64

	// SplitUnmodified must not attempt a match at pos == size for non-empty strings,
	// while still matching at pos == 0 for empty strings.
	v, err := runScript(cx, "split-before-end", `
		const ascii = "a".repeat(40);
		const splitAscii = ascii.split(/$(?<=(a|b){40})/);
		const nonAscii = "😀".repeat(20);
		const splitNonAscii = nonAscii.split(/$(?<=(😀|😁){20})/u);
		const splitEmpty = "".split(/(?:)/);
		splitAscii.length === 1 && splitAscii[0] === ascii &&
			splitNonAscii.length === 1 && splitNonAscii[0] === nonAscii &&
			splitEmpty.length === 0;
	`)
	if err != nil {
		t.Fatalf("split-before-end: %v", err)
	}
	if !heap.ToBoolean(v) {
		t.Errorf("split-before-end: got %v, want true", v)
	}

	// replaceRegExp and replaceRegExpSubst must keep lastIndex and legacy RegExp statics
	// consistent with the slow path when a backtrack limit RangeError is thrown.
	v, err = runScript(cx, "replace-overflow-state", `
		const tail = "ab".repeat(30);

		const r1 = /(a|b){40}/g;
		r1.lastIndex = 7;
		let c1 = false;
		try { tail.replace(r1, "X"); } catch (e) { c1 = e instanceof RangeError; }

		const r2 = /(a|b){40}/g;
		r2.lastIndex = 9;
		let c2 = false;
		try { tail.replace(r2, "[$1]"); } catch (e) { c2 = e instanceof RangeError; }

		const r3 = /x|((a|b){40})/g;
		r3.lastIndex = 99;
		let c3 = false;
		try { ("x" + tail).replace(r3, "Y"); } catch (e) { c3 = e instanceof RangeError; }
		const r3LastIndex = r3.lastIndex;
		const r3LastMatch = RegExp.lastMatch;

		const r4 = /(x)|((a|b){40})/g;
		r4.lastIndex = 99;
		let c4 = false;
		try { ("x" + tail).replace(r4, "[$1]"); } catch (e) { c4 = e instanceof RangeError; }
		const r4LastIndex = r4.lastIndex;
		const r4LastMatch = RegExp.lastMatch;
		const r4Cap1 = RegExp.$1;

		const r5 = /(?<=x)|((a|b){40})/g;
		let c5 = false;
		try { ("x" + tail).replace(r5, "Z"); } catch (e) { c5 = e instanceof RangeError; }
		const r5LastIndex = r5.lastIndex;
		const r5LastMatch = RegExp.lastMatch;

		const r6 = /x|((a|b){40})/g;
		let c6 = false;
		try { ("😀x" + tail).replace(r6, "W"); } catch (e) { c6 = e instanceof RangeError; }
		const r6LastIndex = r6.lastIndex;
		const r6LastMatch = RegExp.lastMatch;

		c1 && r1.lastIndex === 0 &&
			c2 && r2.lastIndex === 0 &&
			c3 && r3LastIndex === 1 && r3LastMatch === "x" &&
			c4 && r4LastIndex === 1 && r4LastMatch === "x" && r4Cap1 === "x" &&
			c5 && r5LastIndex === 2 && r5LastMatch === "" &&
			c6 && r6LastIndex === 3 && r6LastMatch === "x";
	`)
	if err != nil {
		t.Fatalf("replace-overflow-state: %v", err)
	}
	if !heap.ToBoolean(v) {
		t.Errorf("replace-overflow-state: got %v, want true", v)
	}

	// StringMatchKernel must update lastIndex after each global match using UTF-16 code-unit
	// indices, including AdvanceStringIndex on empty matches across surrogate pairs.
	v, err = runScript(cx, "match-overflow-state", `
		(() => {
			const tail = "ab".repeat(30);

			const m1 = /x|((a|b){40})/g;
			m1.lastIndex = 50;
			let c1 = false;
			try { ("x" + tail).match(m1); } catch (e) { c1 = e instanceof RangeError; }
			const m1LastIndex = m1.lastIndex;
			const m1LastMatch = RegExp.lastMatch;

			const m2 = /x|((a|b){40})/g;
			let c2 = false;
			try { ("😀x" + tail).match(m2); } catch (e) { c2 = e instanceof RangeError; }
			const m2LastIndex = m2.lastIndex;
			const m2LastMatch = RegExp.lastMatch;

			const m3 = /(?=😀)|((a|b){40})/gu;
			let c3 = false;
			try { ("😀" + tail).match(m3); } catch (e) { c3 = e instanceof RangeError; }
			const m3LastIndex = m3.lastIndex;

			return c1 && m1LastIndex === 1 && m1LastMatch === "x" &&
				c2 && m2LastIndex === 3 && m2LastMatch === "x" &&
				c3 && m3LastIndex === 2;
		})();
	`)
	if err != nil {
		t.Fatalf("match-overflow-state: %v", err)
	}
	if !heap.ToBoolean(v) {
		t.Errorf("match-overflow-state: got %v, want true", v)
	}
}

func TestAsyncGeneratorDrainQueueNoRecursion(t *testing.T) {
	t.Run("interrupt", func(t *testing.T) {
		cx := newTestContext(t)
		cause := errors.New("stop")
		stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			cx.Interrupt(cause)
			return heap.Undefined
		})
		if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
			t.Fatal(err)
		}
		countKey := cx.Intern("count")
		src := `
			async function* ag() {}
			const g = ag();
			const p = Promise.resolve();
			var count = 0;
			Object.defineProperty(p, "constructor", {
				get() {
					if (++count === 5000) {
						stop();
					}
					g.return(p);
					throw 0;
				},
			});
			g.return(p);
		`
		if _, err := runScript(cx, "drain-interrupt", src); !errors.Is(err, cause) {
			t.Errorf("got %v, want %v", err, cause)
		}
		v, ok := heap.DiagnosticDataProperty(cx.GlobalObject().Object(), countKey)
		if !ok || !v.IsNumber() || v.Number() != 5000 {
			t.Errorf("count = %v (ok=%v), want 5000", v, ok)
		}
	})
}

func TestInterruptCacheSweep(t *testing.T) {
	cx := newTestContext(t)
	cause := errors.New("stop during cache sweep")
	if err := engine.InterruptCacheSweep(cx, cause); !errors.Is(err, cause) {
		t.Errorf("cache sweep returned %v, want interruption with %v", err, cause)
	}
	if cx.Running() {
		t.Error("agent still running after the interrupted sweep")
	}
}

func TestApplyFwdLargeArgc(t *testing.T) {
	t.Run("interrupt", func(t *testing.T) {
		for _, mode := range []string{"no-extra", "with-extra"} {
			t.Run(mode, func(t *testing.T) {
				cx := newTestContext(t)
				cause := errors.New("stop during applyfwd")
				body := `return a + b;`
				if mode == "with-extra" {
					body = `return a + arguments.length;`
				}
				setup := `
					"use strict";
					function target(a, b) { ` + body + ` }
					function fwd() {
						return target.apply(null, arguments);
					}
					const args = new Array(20000).fill(7);
				`
				if _, err := runScript(cx, "setup", setup); err != nil {
					t.Fatalf("setup: %v", err)
				}
				cx.Interrupt(cause)
				_, err := runScript(cx, "call", `fwd.apply(null, args);`)
				if !errors.Is(err, cause) {
					t.Errorf("got %v, want %v", err, cause)
				}
			})
		}
	})
}

func TestInterruptSubChunkLiteralRegExpReplace(t *testing.T) {
	cx := newTestContext(t)
	if _, err := runScript(cx, "setup", `var s = "a".repeat(65536);`); err != nil {
		t.Fatalf("setup: %v", err)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		cx.Interrupt(nil)
	}()
	start := time.Now()
	_, err := runScript(cx, "replace", `for (let i = 0; i < 100000; i++) { s.replace(/a/g, "b"); }`)
	elapsed := time.Since(start)
	if _, ok := errors.AsType[*engine.InterruptedError](err); !ok {
		t.Errorf("got %v, want *engine.InterruptedError", err)
	}
	if elapsed > 2*time.Second {
		t.Errorf("cancellation took %v, want <= 2s", elapsed)
	}
}

func TestRegExpLiteralGlobalNonASCIILinear(t *testing.T) {
	// 10,000 repeats of "éa" = 30,000 bytes (<= 64 KiB kernel limit), 20,000 UTF-16 units.
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "exec-global",
			src:  `var re = /a/g, n = 0; while (re.exec(s) !== null) n++; n;`,
		},
		{
			name: "test-global",
			src:  `var re = /a/g, n = 0; while (re.test(s)) n++; n;`,
		},
		{
			name: "exec-sticky",
			src:  `var re = /éa/y, n = 0; while (re.exec(s) !== null) n++; n;`,
		},
		{
			name: "test-sticky",
			src:  `var re = /éa/y, n = 0; while (re.test(s)) n++; n;`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			if _, err := runScript(cx, "setup", `var s = "éa".repeat(10000);`); err != nil {
				t.Fatalf("setup: %v", err)
			}
			heap.PollerStartPollWatchdog(&cx.Poller, 0, nil)
			v, err := runScript(cx, tc.name, tc.src)
			polls, _ := heap.PollerStopPollWatchdog(&cx.Poller)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if got := v.Number(); got != 10000 {
				t.Errorf("%s: matches = %v, want 10000", tc.name, got)
			}
			// O(N) work over 30,000 bytes triggers only a handful of polls, whereas O(N^2)
			// rescanning from offset 0 triggers > 2,000 polls.
			if polls > 100 {
				t.Errorf("%s: polls = %d, want <= 100 (O(N) non-ASCII literal scan)", tc.name, polls)
			}
		})
	}
}

func TestInterruptSubChunkStringIndexOf(t *testing.T) {
	cx := newTestContext(t)
	if _, err := runScript(cx, "setup", `var s = "a".repeat(512 * 1024);`); err != nil {
		t.Fatalf("setup: %v", err)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		cx.Interrupt(nil)
	}()
	start := time.Now()
	_, err := runScript(cx, "indexOf", `for (let i = 0; i < 100000; i++) { s.indexOf("xyz"); }`)
	elapsed := time.Since(start)
	if _, ok := errors.AsType[*engine.InterruptedError](err); !ok {
		t.Errorf("got %v, want *engine.InterruptedError", err)
	}
	if elapsed > 2*time.Second {
		t.Errorf("cancellation took %v, want <= 2s", elapsed)
	}
}

func TestInterruptSubChunkKernels(t *testing.T) {
	cases := []struct {
		name  string
		setup string
		loop  string
	}{
		{
			name:  "ArrayFillPackedInts",
			setup: `var a = new Array(32768).fill(1);`,
			loop:  `for (let i = 0; i < 1000000; i++) { a.fill(2); }`,
		},
		{
			name:  "ArrayFillPackedNums",
			setup: `var a = new Array(32768).fill(1.5);`,
			loop:  `for (let i = 0; i < 1000000; i++) { a.fill(2.5); }`,
		},
		{
			name:  "ArrayFillBoxed",
			setup: `var o = {}; var a = new Array(32768).fill(o);`,
			loop:  `for (let i = 0; i < 1000000; i++) { a.fill(o); }`,
		},
		{
			name:  "ArrayIncludes",
			setup: `var a = new Array(32768).fill(1);`,
			loop:  `for (let i = 0; i < 1000000; i++) { a.includes(2); }`,
		},
		{
			name:  "ArrayIndexOf",
			setup: `var a = new Array(32768).fill(1.5);`,
			loop:  `for (let i = 0; i < 1000000; i++) { a.indexOf(2.5); }`,
		},
		{
			name:  "ArrayIndexOfLongStrings",
			setup: `var x = "a".repeat(256); var y = "a".repeat(255) + "b"; var a = new Array(1024).fill(x);`,
			loop:  `for (let i = 0; i < 1000000; i++) { a.indexOf(y); }`,
		},
		{
			name:  "ArrayLastIndexOf",
			setup: `var a = new Array(32768).fill("x");`,
			loop:  `for (let i = 0; i < 1000000; i++) { a.lastIndexOf("y"); }`,
		},
		{
			name:  "ArrayReverse",
			setup: `var a = new Array(65536).fill(1);`,
			loop:  `for (let i = 0; i < 1000000; i++) { a.reverse(); }`,
		},
		{
			name:  "ArrayCopyWithin",
			setup: `var a = new Array(32768).fill(1);`,
			loop:  `for (let i = 0; i < 1000000; i++) { a.copyWithin(0, 1); }`,
		},
		{
			name:  "ArraySlice",
			setup: `var a = new Array(32768).fill(1);`,
			loop:  `for (let i = 0; i < 1000000; i++) { a.slice(); }`,
		},
		{
			name:  "RegExpExecLiteral",
			setup: `var s = "a".repeat(65536); var re = /xyz/;`,
			loop:  `for (let i = 0; i < 1000000; i++) { re.exec(s); }`,
		},
		{
			name:  "RegExpExecPattern",
			setup: `var s = "a".repeat(65536); var re = /x+y/;`,
			loop:  `for (let i = 0; i < 1000000; i++) { re.exec(s); }`,
		},
		{
			name:  "RegExpTestLiteral",
			setup: `var s = "a".repeat(65536); var re = /xyz/;`,
			loop:  `for (let i = 0; i < 1000000; i++) { re.test(s); }`,
		},
		{
			name:  "RegExpTestPattern",
			setup: `var s = "a".repeat(65536); var re = /x+y/;`,
			loop:  `for (let i = 0; i < 1000000; i++) { re.test(s); }`,
		},
		{
			name:  "StringReplaceString",
			setup: `var s = "a".repeat(65536);`,
			loop:  `for (let i = 0; i < 1000000; i++) { s.replace("xyz", "b"); }`,
		},
		{
			name:  "StringReplacePattern",
			setup: `var s = "a".repeat(65536); var re = /x+y/g;`,
			loop:  `for (let i = 0; i < 1000000; i++) { s.replace(re, "b"); }`,
		},
		{
			name:  "StringSplitRegExp",
			setup: `var s = "a".repeat(65536); var re = /xyz/;`,
			loop:  `for (let i = 0; i < 1000000; i++) { s.split(re); }`,
		},
		{
			name:  "StringMatchRegExp",
			setup: `var s = "a".repeat(65536); var re = /xyz/g;`,
			loop:  `for (let i = 0; i < 1000000; i++) { s.match(re); }`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			if _, err := runScript(cx, "setup", tc.setup); err != nil {
				t.Fatalf("setup: %v", err)
			}
			go func() {
				time.Sleep(20 * time.Millisecond)
				cx.Interrupt(nil)
			}()
			start := time.Now()
			_, err := runScript(cx, "loop", tc.loop)
			elapsed := time.Since(start)
			if _, ok := errors.AsType[*engine.InterruptedError](err); !ok {
				t.Errorf("got %v, want *engine.InterruptedError", err)
			}
			if elapsed > 2*time.Second {
				t.Errorf("cancellation took %v, want <= 2s", elapsed)
			}
		})
	}
}

func TestInterruptControlFlowFixes(t *testing.T) {
	t.Run("DeepBindInstanceOfTryCatch", func(t *testing.T) {
		cx := newTestContext(t)
		cause := errors.New("stop-instanceof")
		n := limits.MaxEngineNatives + 200
		setup := `var f = function() {}; for (var i = 0; i < ` + itoa(n) + `; i++) { f = f.bind(null); } var caught = false;`
		if _, err := runScript(cx, "setup", setup); err != nil {
			t.Fatalf("setup: %v", err)
		}
		go func() {
			time.Sleep(10 * time.Millisecond)
			cx.Interrupt(cause)
		}()
		_, err := runScript(cx, "loop", `
			for (var j = 0; j < 100000; j++) {
				try {
					({}) instanceof f;
				} catch (e) {
					caught = true;
				}
			}
		`)
		if !errors.Is(err, cause) {
			t.Errorf("got %v, want %v", err, cause)
		}
		caughtKey := cx.Intern("caught")
		v, ok := heap.DiagnosticDataProperty(cx.GlobalObject().Object(), caughtKey)
		if !ok || !v.IsBool() || heap.ToBoolean(v) {
			t.Errorf("caught = %v (ok=%v), want false", v, ok)
		}
	})

	t.Run("UnwindManyHandlers", func(t *testing.T) {
		cx := newTestContext(t)
		cause := errors.New("stop-unwind")
		// Build a function with 2000 unreachable try/catch handlers and recurse 200 frames.
		src := `function f(n) {
			if (false) { ` + strings.Repeat("try { a(); } catch (e) {} ", 2000) + ` }
			if (n > 0) return f(n - 1);
			throw 1;
		}`
		if _, err := runScript(cx, "setup", src); err != nil {
			t.Fatalf("setup: %v", err)
		}
		go func() {
			time.Sleep(20 * time.Millisecond)
			cx.Interrupt(cause)
		}()
		start := time.Now()
		_, err := runScript(cx, "loop", `for (var i = 0; i < 100000; i++) { try { f(200); } catch (e) {} }`)
		elapsed := time.Since(start)
		if !errors.Is(err, cause) {
			t.Errorf("got %v, want %v", err, cause)
		}
		if elapsed > 2*time.Second {
			t.Errorf("cancellation took %v, want <= 2s", elapsed)
		}
	})

	t.Run("FindScopeAndOpenScopes", func(t *testing.T) {
		cx := newTestContext(t)
		cause := errors.New("stop-scopes")
		const depth = 64
		setup := `
			var target = { x: 1 };
			var empty = {};
			var lookup;
			with (target) {
				` + strings.Repeat("with (empty) { ", depth) + `
				lookup = function() { return x; };
				` + strings.Repeat("} ", depth) + `
			}
		`
		if _, err := runScript(cx, "setup", setup); err != nil {
			t.Fatalf("setup: %v", err)
		}
		go func() {
			time.Sleep(20 * time.Millisecond)
			cx.Interrupt(cause)
		}()
		start := time.Now()
		_, err := runScript(cx, "loop", `for (var i = 0; i < 1000000; i++) { lookup(); }`)
		elapsed := time.Since(start)
		if !errors.Is(err, cause) {
			t.Errorf("got %v, want %v", err, cause)
		}
		if elapsed > 2*time.Second {
			t.Errorf("cancellation took %v, want <= 2s", elapsed)
		}
	})

	t.Run("ReverseClosureCapture", func(t *testing.T) {
		for _, isGen := range []bool{false, true} {
			name := "function"
			if isGen {
				name = "generator"
			}
			t.Run(name, func(t *testing.T) {
				cx := newTestContext(t)
				const n = 2000
				var b strings.Builder
				if isGen {
					b.WriteString("function* outer() {\n")
				} else {
					b.WriteString("function outer() {\n")
				}
				for i := range n {
					b.WriteString("let v")
					b.WriteString(itoa(i))
					b.WriteString(" = ")
					b.WriteString(itoa(i))
					b.WriteString(";\n")
				}
				// Capture a high register first so the second closure exercises the merge path
				// when batch-inserting reverse-ordered open upvalues.
				b.WriteString("let pre = () => { v")
				b.WriteString(itoa(n - 1))
				b.WriteString("++; return v")
				b.WriteString(itoa(n - 1))
				b.WriteString("; };\n")
				// Capture all locals in reverse order as mutable open upvalues.
				b.WriteString("let c = () => { let s = 0; ")
				for i := n - 1; i >= 0; i-- {
					b.WriteString("v")
					b.WriteString(itoa(i))
					b.WriteString(" += 0; s += v")
					b.WriteString(itoa(i))
					b.WriteString("; ")
				}
				b.WriteString("return s; };\n")
				if isGen {
					b.WriteString("yield pre() - 1 + c();\n}\nouter().next().value;")
				} else {
					b.WriteString("return pre() - 1 + c();\n}\nouter();")
				}
				start := time.Now()
				v, err := runScript(cx, "capture", b.String())
				if err != nil {
					t.Fatalf("runScript: %v", err)
				}
				want := float64(n-1) + float64(n*(n-1)/2+1)
				if !v.IsNumber() || v.Number() != want {
					t.Errorf("got %v, want %v", v, want)
				}
				if elapsed := time.Since(start); elapsed > 5*time.Second {
					t.Errorf("reverse closure capture took %v, want <= 5s", elapsed)
				}
			})
		}
	})
}

func TestInterruptOnHugeGlobalPropertyAccess(t *testing.T) {
	hugeStr := strings.Repeat("a", 1<<20)
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			name: "get",
			src:  `for (let i = 0; i < 64; i++) { globalThis[huge]; if (i === 1) stop(); }`,
		},
		{
			name: "delete",
			src:  `for (let i = 0; i < 64; i++) { delete globalThis[huge]; if (i === 1) stop(); }`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			cause := errors.New("stop")
			huge := cx.HostString(hugeStr, engine.PanicOnOverflow)
			if err := cx.HostSet(cx.GlobalObject(), cx.HostString("huge", engine.PanicOnOverflow), huge); err != nil {
				t.Fatal(err)
			}
			stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
				cx.Interrupt(cause)
				return heap.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			if _, err := runScript(cx, tc.name, tc.src); !errors.Is(err, cause) {
				t.Errorf("got %v, want %v", err, cause)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Errorf("globalThis[huge] %s took %v, want <= 2s", tc.name, elapsed)
			}
		})
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestForInVisitedAllocAndPollStep(t *testing.T) {
	t.Run("PollStepOnEnumerable", func(t *testing.T) {
		cx := newTestContext(t)
		cause := errors.New("forin-stop")
		stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			cx.Interrupt(cause)
			return heap.Undefined
		})
		if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
			t.Fatal(err)
		}
		visitsKey := cx.Intern("visits")
		src := `
			var proto = {};
			for (var i = 0; i < 64; i++) proto["k" + i] = i;
			var obj = { __proto__: proto, a: 1 };
			var visits = 0;
			for (var k in obj) {
				visits++;
				if (visits === 2) stop();
			}
		`
		if _, err := runScript(cx, "forin_pollstep", src); !errors.Is(err, cause) {
			t.Errorf("got %v, want %v", err, cause)
		}
		v, ok := heap.DiagnosticDataProperty(cx.GlobalObject().Object(), visitsKey)
		if !ok || !v.IsNumber() || v.Number() != 2 {
			t.Errorf("visits = %v (ok=%v), want 2", v, ok)
		}
	})

	t.Run("VisitedMapAllocAccounting", func(t *testing.T) {
		cx, host := engine.NewExecutionContext(nil)
		// Enough prototype keys to cross poll.Interval bytes of visited map entry accounting.
		n := poll.AllocLimit[heap.PropKey]() + 64
		src := `
			var proto = {};
			for (var i = 0; i < ` + itoa(n) + `; i++) proto["p" + i] = i;
			var obj = { __proto__: proto, a: 1 };
		`
		if _, err := runScript(cx, "forin_setup", src); err != nil {
			t.Fatalf("setup: %v", err)
		}
		cause := errors.New("forin-visited-alloc")
		var evalErr error
		polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
			_, evalErr = runScript(cx, "forin_loop", `for (var k in obj) {}`)
		})
		if !errors.Is(evalErr, cause) {
			t.Errorf("for..in error = %v (polls=%d), want %v", evalErr, polls, cause)
		}
	})
}

func TestStraightLineAndAllocOpsPollCharging(t *testing.T) {
	t.Run("StraightLineBlock", func(t *testing.T) {
		cx := newTestContext(t)
		cause := errors.New("straightline-stop")
		stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
			cx.Interrupt(cause)
			return heap.Undefined
		})
		if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
			t.Fatal(err)
		}
		doneKey := cx.Intern("done")
		src := "var x = 0, done = false; stop();\n" + strings.Repeat("x = x + 1;\n", 6000) + "done = true;\n"
		if _, err := runScript(cx, "straightline", src); !errors.Is(err, cause) {
			t.Errorf("straight-line error = %v, want %v", err, cause)
		}
		v, ok := heap.DiagnosticDataProperty(cx.GlobalObject().Object(), doneKey)
		if !ok || !v.IsBool() || heap.ToBoolean(v) {
			t.Errorf("done = %v (ok=%v), want false", v, ok)
		}
	})

	for _, tc := range []struct {
		name string
		stmt string
	}{
		{
			name: "OpNewObject",
			stmt: "var _o = {};\n",
		},
		{
			name: "OpNewObjectLit",
			stmt: "var _o = {a: 1, b: 2};\n",
		},
		{
			name: "OpClosure",
			stmt: "var _f = () => {};\n",
		},
		{
			name: "OpRegExp",
			stmt: "var _r = /a/;\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx, host := engine.NewExecutionContext(nil)
			src := strings.Repeat(tc.stmt, 2000)
			script, err := cx.ParseScript(nil, tc.name+".js", wtf8.String(src))
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			var evalErr error
			polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
				_, _, evalErr = script.ScriptEvaluation()
			})
			if evalErr != nil {
				t.Errorf("eval error: %v", evalErr)
			}
			if polls == 0 {
				t.Errorf("%s polls = 0 after 2000 allocations, want > 0", tc.name)
			}
		})
	}
}

func TestFinalizationRegistryRegisterAllocCharging(t *testing.T) {
	cx := newTestContext(t)
	cb := cx.NewFunction("cb", func(*engine.ExecutionContext, heap.Value, []heap.Value) heap.Value {
		return heap.Undefined
	})
	frObj := cx.NewFinalizationRegistryObject(cx.Intrinsic(heap.IntrinsicObjectPrototype), cb.Object())
	reg := engine.FinalizationRegistryData(heap.ObjectValue(frObj))
	if reg == nil {
		t.Fatal("FinalizationRegistryData returned nil")
	}
	target := heap.RawObjectValue(cx.NewOrdinaryObject())
	token := heap.RawObjectValue(cx.NewOrdinaryObject())
	n := poll.AllocLimit[uint64]() + 64

	cause := errors.New("fr-register-stop")
	cx.Interrupt(cause)
	var caught *heap.InterruptSignal
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				if sig, ok := rec.(*heap.InterruptSignal); ok {
					caught = sig
					return
				}
				panic(rec)
			}
		}()
		for i := range n {
			reg.Register(cx, target, heap.Number(float64(i)), token)
		}
	}()
	if caught == nil || !errors.Is(caught.Cause, cause) {
		t.Errorf("FinalizationRegistry.Register interrupt = %v, want cause %v", caught, cause)
	}
}

func TestInterruptStraightLineExecQuiet(t *testing.T) {
	cx := newTestContext(t)
	engine.SetExecTier(cx, engine.ExecTierQuiet)
	cause := errors.New("quiet-straightline-stop")
	stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
		cx.Interrupt(cause)
		return heap.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
		t.Fatal(err)
	}
	doneKey := cx.Intern("done")
	src := "var x = 0n, done = false; stop();\n" + strings.Repeat("x = x + 1n;\n", 6000) + "done = true;\n"
	if _, err := runScript(cx, "quiet-straightline", src); !errors.Is(err, cause) {
		t.Errorf("execQuiet straight-line error = %v, want %v", err, cause)
	}
	v, ok := heap.DiagnosticDataProperty(cx.GlobalObject().Object(), doneKey)
	if !ok || !v.IsBool() || heap.ToBoolean(v) {
		t.Errorf("done = %v (ok=%v), want false", v, ok)
	}
}

func TestInterruptStraightLineExpressionsAndDeadBranch(t *testing.T) {
	repeatJoin := func(s, sep string, n int) string {
		var b strings.Builder
		b.Grow((len(s) + len(sep)) * n)
		for i := range n {
			if i > 0 {
				b.WriteString(sep)
			}
			b.WriteString(s)
		}
		return b.String()
	}

	switchCases := "var done = false; stop(); switch (-1) { " + strings.Repeat("case 1: break; ", 5000) + "} done = true;"

	var deadBranch strings.Builder
	deadBranch.WriteString("var x = 0, done = false; stop(); while (true) { ")
	for range 4 {
		deadBranch.WriteString(strings.Repeat("x = x + 1; ", 1500))
		deadBranch.WriteString("if (false) continue; ")
	}
	deadBranch.WriteString("break; } done = true;")

	testCases := []struct {
		name string
		src  string
	}{
		{
			name: "SequenceExpr",
			src:  "var x = 0, done = false; stop(); (" + repeatJoin("x++", ",", 5000) + "); done = true;",
		},
		{
			name: "BinaryChain",
			src:  "var o = {a: 1}, x = 1, done = false; stop(); x = " + repeatJoin("o.a", "+", 2500) + "; done = true;",
		},
		{
			name: "SwitchCases",
			src:  switchCases,
		},
		{
			name: "DeadBranchBackwardJump",
			src:  deadBranch.String(),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			cause := errors.New("expr-stop-" + tc.name)
			stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ heap.Value, _ []heap.Value) heap.Value {
				cx.Interrupt(cause)
				return heap.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
				t.Fatal(err)
			}
			doneKey := cx.Intern("done")
			if _, err := runScript(cx, tc.name, tc.src); !errors.Is(err, cause) {
				t.Errorf("%s error = %v, want %v", tc.name, err, cause)
			}
			v, ok := heap.DiagnosticDataProperty(cx.GlobalObject().Object(), doneKey)
			if !ok || !v.IsBool() || heap.ToBoolean(v) {
				t.Errorf("%s: done = %v (ok=%v), want false", tc.name, v, ok)
			}
		})
	}
}

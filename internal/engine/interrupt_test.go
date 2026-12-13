// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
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
			stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
				cx.Interrupt(cause)
				return storage.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("stop"), stop); err != nil {
				t.Fatal(err)
			}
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
			v, err := runScript(cx, "after interruption", "visits")
			if err != nil {
				t.Fatal(err)
			}
			if !v.IsNumber() || v.Number() != 1 {
				t.Errorf("visits = %v, want 1", v)
			}
		})
	}
}

func TestInterruptOnLongFunctionReturn(t *testing.T) {
	cx := newTestContext(t)
	cause := errors.New("stop")
	stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
		cx.Interrupt(cause)
		return storage.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("stop"), stop); err != nil {
		t.Fatal(err)
	}
	src := `var returned = 0;
		function f(n) {
			var x = 0;
			if (n === 0) {
				stop();
			} else {
				f(n - 1);
			}
			` + strings.Repeat("x++;", storage.PollReturnCodeLen) + `
			returned++;
		}
		f(3);`
	if _, err := runScript(cx, "return", src); !errors.Is(err, cause) {
		t.Errorf("got %v, want %v", err, cause)
	}
	v, err := runScript(cx, "after interruption", "returned")
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsNumber() || v.Number() != 1 {
		t.Errorf("returned = %v, want 1", v)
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
			stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
				cx.Interrupt(cause)
				return storage.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("stop"), stop); err != nil {
				t.Fatal(err)
			}
			src := `var handlers = 0;` + tc.body + `try { f(3); } catch (e) {}`
			if _, err := runScript(cx, tc.name, src); !errors.Is(err, cause) {
				t.Errorf("got %v, want %v", err, cause)
			}
			v, err := runScript(cx, "after interruption", "handlers")
			if err != nil {
				t.Fatal(err)
			}
			if !v.IsNumber() || v.Number() != 0 {
				t.Errorf("handlers = %v, want 0", v)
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
				` + strings.Repeat("x++;", storage.PollReturnCodeLen) + `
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
	cx.StartPollWatchdog(0)
	v, err := runScript(cx, "compare", `a.localeCompare(b)`)
	polls, _ := cx.StopPollWatchdog()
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
	sub := cx.NewString(wtf8.String("\xed\xb0\x80" + strings.Repeat("x", parts*storage.PollInterval)))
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
		pass func(cx *engine.ExecutionContext, o *storage.Object)
	}{
		{
			name: "search for an enumerable property",
			src:  `for (i = 0; i < 1 << 16; i++) Object.defineProperty(o, "p" + i, { value: 0 });`,
			pass: func(cx *engine.ExecutionContext, o *storage.Object) {
				o.Shape().HasEnumerableString()
			},
		},
		{
			name: "search for an element",
			src:  `for (i = 0; i < 1 << 17; i++) o[i] = 0; for (i = 0; i < 1 << 16; i++) delete o[i];`,
			pass: func(cx *engine.ExecutionContext, o *storage.Object) {
				o.HasElement()
			},
		},
		{
			name: "copy of elements",
			src:  `o.p = 0; for (i = 0; i <= 1 << 20; i++) o[i] = 0;`,
			pass: func(cx *engine.ExecutionContext, o *storage.Object) {
				cx.NewOrdinaryObject().TakeDataProperties(o)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			pass := cx.NewFunction("pass", func(cx *engine.ExecutionContext, _ storage.Value, args []storage.Value) storage.Value {
				cx.Interrupt(nil)
				tc.pass(cx, args[0].Object())
				t.Error("the pass ended")
				return storage.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("pass"), pass); err != nil {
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
	stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
		cx.Interrupt(cause)
		return storage.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("stop"), stop); err != nil {
		t.Fatal(err)
	}
	// The elements that remain keep the storage, so that the removed ones are cleared.
	const src = `var done = false, a = new Array(3 << 20).fill(0); stop(); a.length = 1 << 20; done = true;`
	if _, err := runScript(cx, "truncation", src); !errors.Is(err, cause) {
		t.Errorf("got %v, want %v", err, cause)
	}
	if done, err := runScript(cx, "done", `done`); err != nil || storage.ToBoolean(done) {
		t.Errorf("the truncation was not interrupted (err: %v)", err)
	}
}

// TestFunctionRealmPollsOnDeepProxyChain checks that functionRealmOrNil polls for interruptions
// when walking deep Proxy and bound-function chains.
func TestFunctionRealmPollsOnDeepProxyChain(t *testing.T) {
	for _, tc := range []struct {
		name string
		wrap func(cx *engine.ExecutionContext, target *storage.Object) *storage.Object
	}{
		{
			name: "proxy chain",
			wrap: func(cx *engine.ExecutionContext, target *storage.Object) *storage.Object {
				handler := storage.ObjectValue(cx.NewOrdinaryObject())
				return cx.ProxyCreate(storage.ObjectValue(target), handler)
			},
		},
		{
			name: "mixed bound and proxy chain",
			wrap: func(cx *engine.ExecutionContext, target *storage.Object) *storage.Object {
				handler := storage.ObjectValue(cx.NewOrdinaryObject())
				b := cx.BoundFunctionCreate(target, storage.Undefined, nil)
				return cx.ProxyCreate(storage.ObjectValue(b), handler)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			cause := errors.New("stop")
			base := cx.NewFunction("base", func(*engine.ExecutionContext, storage.Value, []storage.Value) storage.Value {
				return storage.Undefined
			}).Object()
			cur := base
			cx.Run(func() {
				for range 2 * storage.PollInterval {
					cur = tc.wrap(cx, cur)
				}
			})
			probe := cx.NewFunction("probe", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
				cx.Interrupt(cause)
				cx.FunctionRealm(cur)
				t.Error("FunctionRealm finished without noticing interruption")
				return storage.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("probe"), probe); err != nil {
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
	var revokedProxy *storage.Object
	cx.Run(func() {
		for range depth {
			ctor = cx.BoundFunctionCreate(ctor, storage.Undefined, nil)
			arrow = cx.BoundFunctionCreate(arrow, storage.Undefined, nil)
		}
		revokedProxy = cx.ProxyCreate(storage.ObjectValue(ctor), storage.ObjectValue(cx.NewOrdinaryObject()))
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
	var cur *storage.Object
	cx.Run(func() {
		cur = cx.NewArray(nil)
		handler := storage.ObjectValue(cx.NewOrdinaryObject())
		for range 2 * storage.PollInterval {
			cur = cx.ProxyCreate(storage.ObjectValue(cur), handler)
		}
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("deepProxy"), storage.ObjectValue(cur)); err != nil {
		t.Fatal(err)
	}
	v, err := runScript(cx, "ok", `Array.isArray(deepProxy)`)
	if err != nil {
		t.Fatalf("Array.isArray(deepProxy) unexpected error: %v", err)
	}
	if !storage.ToBoolean(v) {
		t.Fatalf("Array.isArray(deepProxy) = %v, want true", v)
	}

	probe := cx.NewFunction("probe", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
		cx.Interrupt(cause)
		cx.IsArray(storage.ObjectValue(cur))
		t.Error("IsArray finished without noticing interruption")
		return storage.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("probe"), probe); err != nil {
		t.Fatal(err)
	}
	if _, err := runScript(cx, "probe", `probe();`); !errors.Is(err, cause) {
		t.Errorf("got %v, want %v", err, cause)
	}
}

// TestPrototypeChainWalksPoll checks that property lookup, instanceof, InheritsHasInstance, and
// SetPrototypeOf poll for interruptions on very deep plain-object prototype chains.
func TestPrototypeChainWalksPoll(t *testing.T) {
	cx := newTestContext(t)
	var leaf, other, fnWithDeepProto, ctor *storage.Object
	var missingKey *storage.Object
	cx.Run(func() {
		cur := cx.NewInstance(nil)
		for range 2 * storage.PollInterval {
			cur = cx.NewInstance(cur)
		}
		leaf = cur
		other = cx.NewOrdinaryObject()
		missingKey = cx.Intern("missingProp")
		fnWithDeepProto = cx.NewFunction("fn", func(*engine.ExecutionContext, storage.Value, []storage.Value) storage.Value {
			return storage.Undefined
		}).Object()
		cx.SetProto(fnWithDeepProto, leaf)
	})
	ctorVal, err := runScript(cx, "ctor", `(function C() {})`)
	if err != nil {
		t.Fatal(err)
	}
	ctor = ctorVal.Object()

	// DiagnosticDataProperty must remain bounded and must not panic with InterruptSignal.
	cx.Interrupt(errors.New("diag-stop"))
	if _, ok := storage.DiagnosticDataProperty(leaf, missingKey); ok {
		t.Errorf("DiagnosticDataProperty(leaf, missingKey) = true, want false")
	}
	cx.ClearInterrupt()

	for _, tc := range []struct {
		name string
		walk func(cx *engine.ExecutionContext)
	}{
		{
			name: "RealmPart.Lookup",
			walk: func(cx *engine.ExecutionContext) {
				cx.Lookup(leaf, missingKey)
			},
		},
		{
			name: "ExecutionContext.Get",
			walk: func(cx *engine.ExecutionContext) {
				cx.Get(leaf, storage.NamedKey(missingKey))
			},
		},
		{
			name: "OrdinaryHasInstance",
			walk: func(cx *engine.ExecutionContext) {
				cx.OrdinaryHasInstance(storage.ObjectValue(ctor), storage.ObjectValue(leaf))
			},
		},
		{
			name: "RealmPart.InheritsHasInstance",
			walk: func(cx *engine.ExecutionContext) {
				cx.InheritsHasInstance(fnWithDeepProto)
			},
		},
		{
			name: "SetPrototypeOf",
			walk: func(cx *engine.ExecutionContext) {
				cx.SetPrototypeOf(other, leaf)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cause := errors.New("stop-" + tc.name)
			probe := cx.NewFunction("probe", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
				cx.Interrupt(cause)
				tc.walk(cx)
				t.Errorf("%s finished without noticing interruption", tc.name)
				return storage.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("probe"), probe); err != nil {
				t.Fatal(err)
			}
			if _, err := runScript(cx, "probe", `probe();`); !errors.Is(err, cause) {
				t.Errorf("got %v, want %v", err, cause)
			}
		})
	}
}

func TestRegExpBacktrackStackLimit(t *testing.T) {
	cx := newTestContext(t)
	cx.RegExpMatcher().MaxStack = 64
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
	if !storage.ToBoolean(v) {
		t.Errorf("got %v, want true", v)
	}
}

func TestRegExpBacktrackStackLimitKernels(t *testing.T) {
	cx := newTestContext(t)
	cx.RegExpMatcher().MaxStack = 64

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
	if !storage.ToBoolean(v) {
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
	if !storage.ToBoolean(v) {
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
	if !storage.ToBoolean(v) {
		t.Errorf("match-overflow-state: got %v, want true", v)
	}
}

func TestAsyncGeneratorDrainQueueNoRecursion(t *testing.T) {
	t.Run("interrupt", func(t *testing.T) {
		cx := newTestContext(t)
		cause := errors.New("stop")
		stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ storage.Value, _ []storage.Value) storage.Value {
			cx.Interrupt(cause)
			return storage.Undefined
		})
		if err := cx.HostSet(cx.GlobalObject(), cx.StringFromGo("stop"), stop); err != nil {
			t.Fatal(err)
		}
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
		v, err := runScript(cx, "after interruption", "count")
		if err != nil {
			t.Fatal(err)
		}
		if !v.IsNumber() || v.Number() != 5000 {
			t.Errorf("count = %v, want 5000", v)
		}
	})

	t.Run("bounded", func(t *testing.T) {
		cx := newTestContext(t)
		src := `
			async function* ag() {}
			const g = ag();
			const p = Promise.resolve();
			var count = 0;
			Object.defineProperty(p, "constructor", {
				get() {
					if (++count < 5000) {
						g.return(p);
					}
					throw 0;
				},
			});
			g.return(p).catch(() => {});
			var done = false;
			g.next().then(r => { done = r.done === true && r.value === undefined; });
		`
		if _, err := runScript(cx, "drain-bounded", src); err != nil {
			t.Fatalf("drain-bounded: %v", err)
		}
		v, err := runScript(cx, "check", "count === 5000 && done")
		if err != nil {
			t.Fatal(err)
		}
		if !storage.ToBoolean(v) {
			t.Errorf("got %v, want true", v)
		}
	})
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestTypedArrayStoreAtInterrupt(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	cause := errors.New("storeat-stop")
	stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
		cx.Interrupt(cause)
		return value.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
		t.Fatal(err)
	}

	// Interrupt on the final element yielded by the iterable so iteration completes and only the
	// storeAt loop runs while interrupted.
	n := 2 * poll.Interval
	src := fmt.Sprintf(`
		const n = %d;
		const iter = {
			[Symbol.iterator]() {
				let i = 0;
				return {
					next() {
						if (i >= n) return { done: true, value: undefined };
						const v = BigInt(i++);
						if (i === n) stop();
						return { done: false, value: v };
					}
				};
			}
		};
		new BigInt64Array(iter);
	`, n)
	script, err := cx.ParseScript(nil, "storeat_interrupt.js", wtf8.String(src))
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	_, _, err = script.ScriptEvaluation()
	if !errors.Is(err, cause) {
		t.Errorf("new BigInt64Array(iter) error = %v, want %v", err, cause)
	}
}

func TestObjectGroupByInterrupt(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	cause := errors.New("groupby-stop")
	stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
		cx.Interrupt(cause)
		return value.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
		t.Fatal(err)
	}

	// Interrupt on the final callback invocation so groupBy finishes and only the result-object
	// property definition loop runs while interrupted.
	n := 2 * poll.Interval
	src := fmt.Sprintf(`
		const n = %d;
		const arr = new Array(n);
		for (let i = 0; i < n; i++) arr[i] = i;
		Object.groupBy(arr, (v, i) => {
			if (i === n - 1) stop();
			return "k" + i;
		});
	`, n)
	script, err := cx.ParseScript(nil, "groupby_interrupt.js", wtf8.String(src))
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	_, _, err = script.ScriptEvaluation()
	if !errors.Is(err, cause) {
		t.Errorf("Object.groupBy error = %v, want %v", err, cause)
	}
}

func TestObjectGroupByCap(t *testing.T) {
	prev := value.SetMaxValueSliceLen(64)
	defer value.SetMaxValueSliceLen(prev)

	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	script, err := cx.ParseScript(nil, "groupby_cap.js", `
		const iter = {
			[Symbol.iterator]() {
				let i = 0;
				return {
					next() {
						if (i >= 200) return { done: true, value: undefined };
						return { done: false, value: i++ };
					}
				};
			}
		};
		let threw = false;
		try {
			Object.groupBy(iter, (v) => "k" + v);
		} catch (e) {
			threw = e instanceof RangeError;
		}
		threw;
	`)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	if !v.IsBool() || !value.ToBoolean(v) {
		t.Errorf("Object.groupBy past cap: got %v, want RangeError", v)
	}
}

func TestStringAndJoinInterrupt(t *testing.T) {
	n := 2 * poll.Interval
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "String.prototype.anchor",
			src: fmt.Sprintf(`
				const s = "a".repeat(%d);
				const arg = { toString() { stop(); return "x"; } };
				s.anchor(arg);
			`, n),
		},
		{
			name: "Array.prototype.join",
			src: fmt.Sprintf(`
				const big = "a".repeat(%d);
				const arr = [{ toString() { stop(); return big; } }, big];
				arr.join(",");
			`, n),
		},
		{
			name: "TypedArray.prototype.join",
			src: fmt.Sprintf(`
				const ta = new Float64Array(%d);
				const sep = { toString() { stop(); return ","; } };
				ta.join(sep);
			`, n),
		},
		{
			name: "Iterator.prototype.join",
			src: fmt.Sprintf(`
				const big = "a".repeat(%d);
				const it = Iterator.from([big, big]);
				const sep = { toString() { stop(); return ","; } };
				it.join(sep);
			`, n),
		},
		{
			name: "Uint8Array.prototype.toBase64",
			src: fmt.Sprintf(`
				const u8 = new Uint8Array(%d);
				stop();
				u8.toBase64();
			`, n),
		},
		{
			name: "Uint8Array.prototype.toHex",
			src: fmt.Sprintf(`
				const u8 = new Uint8Array(%d);
				stop();
				u8.toHex();
			`, n),
		},
		{
			name: "Array.prototype.toSpliced",
			src: fmt.Sprintf(`
				const arr = new Array(%d).fill(1);
				const idx = { valueOf() { stop(); return 0; } };
				arr.toSpliced(idx, 0, 2);
			`, n),
		},
		{
			name: "Array.prototype.toSpliced boxed",
			src: fmt.Sprintf(`
				const arr = new Array(%d).fill(null);
				const idx = { valueOf() { stop(); return 0; } };
				arr.toSpliced(idx, 1, null);
			`, n),
		},
		{
			name: "Array.prototype.toReversed boxed",
			src: fmt.Sprintf(`
				const arr = new Array(%d).fill(null);
				stop();
				arr.toReversed();
			`, n),
		},
		{
			name: "Array.prototype.with boxed",
			src: fmt.Sprintf(`
				const arr = new Array(%d).fill(null);
				const idx = { valueOf() { stop(); return 0; } };
				arr.with(idx, null);
			`, n),
		},
		{
			name: "Object.assign boxed",
			src: fmt.Sprintf(`
				const arr = new Array(%d).fill(null);
				const trigger = { get a() { stop(); return 1; } };
				Object.assign({}, trigger, arr);
			`, n),
		},
		{
			name: "BigInt long whitespace",
			src: fmt.Sprintf(`
				const spaces = " ".repeat(%d);
				BigInt({ toString() { stop(); return spaces; } });
			`, n),
		},
		{
			name: "AsyncDisposableStack.prototype.disposeAsync",
			src: fmt.Sprintf(`
				const stack = new AsyncDisposableStack();
				for (let i = 0; i < %d; i++) stack.use(null);
				stack.defer(() => {
					stop();
					throw new Error("boom");
				});
				stack.disposeAsync();
			`, n),
		},
		{
			name: "Iterator.zip closeAll",
			src: fmt.Sprintf(`
				const iters = [];
				for (let i = 0; i < %d; i++) {
					iters.push({
						[Symbol.iterator]() {
							return { next() { return { done: false, value: 1 }; } };
						}
					});
				}
				iters.push({
					[Symbol.iterator]() {
						return {
							next() { return { done: false, value: 1 }; },
							return() {
								stop();
								return { done: true, value: undefined };
							}
						};
					}
				});
				const z = Iterator.zip(iters);
				z.return();
			`, n),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			cause := errors.New("stop-" + tc.name)
			stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
				cx.Interrupt(cause)
				return value.Undefined
			})
			if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
				t.Fatal(err)
			}
			script, err := cx.ParseScript(nil, "interrupt.js", wtf8.String(tc.src))
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			_, _, err = script.ScriptEvaluation()
			if !errors.Is(err, cause) {
				t.Errorf("%s error = %v, want %v", tc.name, err, cause)
			}
		})
	}
}

func TestDisposableStackCap(t *testing.T) {
	prev := value.SetMaxValueSliceLen(64)
	defer value.SetMaxValueSliceLen(prev)

	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	script, err := cx.ParseScript(nil, "disposablestack_cap.js", `
		const stack = new AsyncDisposableStack();
		let threw = false;
		try {
			for (let i = 0; i < 200; i++) {
				stack.use(null);
			}
		} catch (e) {
			threw = e instanceof RangeError;
		}
		threw;
	`)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	if !v.IsBool() || !value.ToBoolean(v) {
		t.Errorf("AsyncDisposableStack.use past cap: got %v, want RangeError", v)
	}
}

func TestPromiseAllKeyedAllocPoll(t *testing.T) {
	n := poll.AllocLimit[value.PropKey]() + 1
	setupSrc := fmt.Sprintf(`
		const obj = {};
		for (let i = 0; i < %d; i++) obj["k" + i] = i;
	`, n)
	code := `Promise.allKeyed(obj);`

	t.Run("Watchdog", func(t *testing.T) {
		cx, host := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(setupSrc))
		if err != nil {
			t.Fatalf("ParseScript(setup): %v", err)
		}
		if _, _, err := setup.ScriptEvaluation(); err != nil {
			t.Fatalf("setup: %v", err)
		}
		script, err := cx.ParseScript(nil, "allkeyed.js", wtf8.String(code))
		if err != nil {
			t.Fatalf("ParseScript: %v", err)
		}
		polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
			_, _, err = script.ScriptEvaluation()
		})
		if err != nil {
			t.Errorf("eval error: %v", err)
		}
		if polls == 0 {
			t.Error("polls = 0, want > 0")
		}
	})

	t.Run("Interrupt", func(t *testing.T) {
		cx, host := engine.NewExecutionContext(nil)
		builtin.Install(cx)
		setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(setupSrc))
		if err != nil {
			t.Fatalf("ParseScript(setup): %v", err)
		}
		if _, _, err := setup.ScriptEvaluation(); err != nil {
			t.Fatalf("setup: %v", err)
		}
		script, err := cx.ParseScript(nil, "allkeyed.js", wtf8.String(code))
		if err != nil {
			t.Fatalf("ParseScript: %v", err)
		}
		cause := errors.New("allKeyed poll budget")
		polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
			_, _, err = script.ScriptEvaluation()
		})
		if !errors.Is(err, cause) {
			t.Errorf("eval error = %v (polls=%d), want %v", err, polls, cause)
		}
	})
}

func TestPromiseCombinatorsPendingAllocPoll(t *testing.T) {
	// 1000 pending-promise elements exceed poll.Interval (64 KiB) of per-element handler/reaction
	// allocation debt across all 6 combinators.
	const n = 1000
	cases := []struct {
		name  string
		setup string
		code  string
	}{
		{
			name:  "all",
			setup: fmt.Sprintf(`const p = new Promise(() => {}); const arr = new Array(%d).fill(p);`, n),
			code:  `Promise.all(arr);`,
		},
		{
			name:  "allSettled",
			setup: fmt.Sprintf(`const p = new Promise(() => {}); const arr = new Array(%d).fill(p);`, n),
			code:  `Promise.allSettled(arr);`,
		},
		{
			name:  "any",
			setup: fmt.Sprintf(`const p = new Promise(() => {}); const arr = new Array(%d).fill(p);`, n),
			code:  `Promise.any(arr);`,
		},
		{
			name:  "race",
			setup: fmt.Sprintf(`const p = new Promise(() => {}); const arr = new Array(%d).fill(p);`, n),
			code:  `Promise.race(arr);`,
		},
		{
			name:  "allKeyed",
			setup: fmt.Sprintf(`const p = new Promise(() => {}); const obj = {}; for (let i = 0; i < %d; i++) obj["k" + i] = p;`, n),
			code:  `Promise.allKeyed(obj);`,
		},
		{
			name:  "allSettledKeyed",
			setup: fmt.Sprintf(`const p = new Promise(() => {}); const obj = {}; for (let i = 0; i < %d; i++) obj["k" + i] = p;`, n),
			code:  `Promise.allSettledKeyed(obj);`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("Watchdog", func(t *testing.T) {
				cx, host := engine.NewExecutionContext(nil)
				builtin.Install(cx)
				setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(tc.setup))
				if err != nil {
					t.Fatalf("ParseScript(setup): %v", err)
				}
				if _, _, err := setup.ScriptEvaluation(); err != nil {
					t.Fatalf("setup: %v", err)
				}
				script, err := cx.ParseScript(nil, "comb.js", wtf8.String(tc.code))
				if err != nil {
					t.Fatalf("ParseScript: %v", err)
				}
				polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
					_, _, err = script.ScriptEvaluation()
				})
				if err != nil {
					t.Errorf("eval error: %v", err)
				}
				if polls == 0 {
					t.Error("polls = 0, want > 0")
				}
			})

			t.Run("Interrupt", func(t *testing.T) {
				cx, host := engine.NewExecutionContext(nil)
				builtin.Install(cx)
				setup, err := cx.ParseScript(nil, "setup.js", wtf8.String(tc.setup))
				if err != nil {
					t.Fatalf("ParseScript(setup): %v", err)
				}
				if _, _, err := setup.ScriptEvaluation(); err != nil {
					t.Fatalf("setup: %v", err)
				}
				script, err := cx.ParseScript(nil, "comb.js", wtf8.String(tc.code))
				if err != nil {
					t.Fatalf("ParseScript: %v", err)
				}
				cause := errors.New("combinator poll budget")
				polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
					_, _, err = script.ScriptEvaluation()
				})
				if !errors.Is(err, cause) {
					t.Errorf("eval error = %v (polls=%d), want %v", err, polls, cause)
				}
			})
		})
	}
}

func TestStringSearchEarlyMatchNoOverPoll(t *testing.T) {
	for _, tc := range []struct {
		name string
		code string
	}{
		{
			name: "replaceAll",
			code: `s.replaceAll(",", ";").length`,
		},
		{
			name: "split",
			code: `s.split(",").length`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx, host := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			setup, err := cx.ParseScript(nil, "setup.js", `const s = "a,".repeat(100000);`)
			if err != nil {
				t.Fatalf("ParseScript(setup): %v", err)
			}
			if _, _, err := setup.ScriptEvaluation(); err != nil {
				t.Fatalf("setup: %v", err)
			}
			script, err := cx.ParseScript(nil, tc.name+".js", wtf8.String(tc.code))
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			var evalErr error
			polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
				_, _, evalErr = script.ScriptEvaluation()
			})
			if evalErr != nil {
				t.Fatalf("eval error: %v", evalErr)
			}
			// 100,000 2-byte matches over a 200 KiB string must not trigger one poll per match.
			if polls > 1000 {
				t.Errorf("%s polls = %d for 100k early matches, want <= 1000", tc.name, polls)
			}
		})
	}
}

func TestBase64EncodeAllocCharging(t *testing.T) {
	cx, host := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	setup, err := cx.ParseScript(nil, "setup.js", `const buf = new Uint8Array(24000);`)
	if err != nil {
		t.Fatalf("ParseScript(setup): %v", err)
	}
	if _, _, err := setup.ScriptEvaluation(); err != nil {
		t.Fatalf("setup: %v", err)
	}
	script, err := cx.ParseScript(nil, "tobase64.js", `buf.toBase64(); buf.toBase64(); buf.toBase64();`)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	var evalErr error
	polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
		_, _, evalErr = script.ScriptEvaluation()
	})
	if evalErr != nil {
		t.Fatalf("eval error: %v", evalErr)
	}
	if polls == 0 {
		t.Error("toBase64 polls = 0, want > 0")
	}
}

func TestArrayToSortedSparseInterruptible(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	cause := errors.New("tosorted-stop")
	stop := cx.NewFunction("stop", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
		cx.Interrupt(cause)
		return value.Undefined
	})
	if err := cx.HostSet(cx.GlobalObject(), cx.HostString("stop", engine.PanicOnOverflow), stop); err != nil {
		t.Fatal(err)
	}

	// Sparse array-like with length 2**32-1: the comparator triggers interruption after
	// collecting the two present elements, so the incremental padding loop must interrupt
	// cleanly instead of attempting a one-shot 64 GiB allocation.
	script, err := cx.ParseScript(nil, "tosorted_sparse_interrupt.js", `
		const o = { 0: 2, 1: 1, length: 0xffffffff };
		Array.prototype.toSorted.call(o, (a, b) => {
			stop();
			return a - b;
		});
	`)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	_, _, err = script.ScriptEvaluation()
	if !errors.Is(err, cause) {
		t.Errorf("Array.prototype.toSorted sparse error = %v, want %v", err, cause)
	}
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
	"weak"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func regExpEscapeFunc(tb testing.TB, cx *engine.ExecutionContext) (value.Value, value.Value) {
	tb.Helper()
	var ctor, escapeFn value.Value
	cx.Run(func() {
		ctor = cx.Get(cx.Global(), cx.KeyOfString("RegExp"))
		escapeFn = cx.Get(ctor.Object(), cx.KeyOfString("escape"))
	})
	return ctor, escapeFn
}

func TestRegExpEscape(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	ctor, escapeFn := regExpEscapeFunc(t, cx)

	t.Run("UnchangedReturnsOriginalValue", func(t *testing.T) {
		escapeObj := escapeFn.Object()
		for _, in := range []wtf8.String{"", "_", "_abc", "_identifier_123", "日本語abc123", "😀_abc123"} {
			var arg value.Value
			cx.Run(func() {
				arg = cx.NewString(in)
			})
			got, err := cx.HostCall(escapeFn, ctor, []value.Value{arg})
			if err != nil {
				t.Fatalf("RegExp.escape(%q) failed: %v", in, err)
			}
			if !value.SameBits(got, arg) || !value.SameValue(nil, got, arg) {
				t.Errorf("RegExp.escape(%q) did not return the original value.Value", in)
			}
			allocs := testing.AllocsPerRun(50, func() {
				cx.Run(func() {
					_ = cx.Call(escapeObj, ctor, arg)
				})
			})
			if allocs != 0 {
				t.Errorf("RegExp.escape(%q) allocated %.0f times, want 0", in, allocs)
			}
		}
	})
}

func TestRegExpEscapeInterrupt(t *testing.T) {
	cases := []struct {
		name string
		in   wtf8.String
	}{
		{
			name: "all_unescaped",
			in:   wtf8.String(strings.Repeat("_", 4<<16)),
		},
		{
			name: "heavily_escaped",
			in:   wtf8.String(strings.Repeat(".*", 2<<16)),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)

			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			var wrapFn value.Value
			var shortDone bool
			cx.Run(func() {
				wrapFn = cx.NewFunction("wrap", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
					cx.Interrupt(ctx.Err())
					if _, changed := builtin.RegExpEscape(cx, "_short"); changed {
						t.Error("short unchanged input reported changed")
					}
					shortDone = true
					_, _ = builtin.RegExpEscape(cx, tc.in)
					t.Error("RegExp.escape finished without polling for interruption")
					return value.Undefined
				})
			})

			_, err := cx.HostCall(wrapFn, value.Undefined, nil)
			if !shortDone {
				t.Fatalf("short RegExp.escape was interrupted before polling loop: %v", err)
			}
			if _, ok := errors.AsType[*engine.InterruptedError](err); !ok {
				t.Fatalf("got err = %v, want *engine.InterruptedError", err)
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("got cause = %v, want context.Canceled", err)
			}
		})
	}
}

func BenchmarkRegExpEscape(b *testing.B) {
	cases := []struct {
		name string
		in   wtf8.String
	}{
		{
			name: "UnchangedASCII",
			in:   "_hello_world_123",
		},
		{
			name: "LeadingAlphanumeric",
			in:   "abc123_def",
		},
		{
			name: "RegexHeavy",
			in:   "https://example.com/path?a=1&b=[2]",
		},
		{
			name: "Unicode",
			in:   wtf8.String("日本語\u00a0hello\u2028world\xed\xa0\x80😀\u3000\xed\xb0\x80"),
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			ctor, escapeFn := regExpEscapeFunc(b, cx)
			escapeObj := escapeFn.Object()

			var inputVal value.Value
			cx.Run(func() {
				inputVal = cx.NewString(tc.in)
			})

			b.ReportAllocs()
			cx.Run(func() {
				for b.Loop() {
					_ = cx.Call(escapeObj, ctor, inputVal)
				}
			})
		})
	}
}

func TestRegExpStringIteratorReleasesInputAndMatcher(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup string
		steps int
	}{
		{
			name:  "global_matchAll_exhausted",
			setup: `("ab".repeat(1024)).matchAll(/ab/g)`,
			steps: 1025,
		},
		{
			name:  "global_matchAll_no_match",
			setup: `("cd".repeat(1024)).matchAll(/ab/g)`,
			steps: 1,
		},
		{
			name:  "nonglobal_symbol_matchAll_single_step",
			setup: `/ab/[Symbol.matchAll]("ab".repeat(1024))`,
			steps: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)

			eval := func(src string) value.Value {
				t.Helper()
				s, err := cx.ParseScript(nil, "test.js", wtf8.String(src))
				if err != nil {
					t.Fatalf("ParseScript: %v", err)
				}
				v, _, err := s.ScriptEvaluation()
				if err != nil {
					t.Fatalf("ScriptEvaluation: %v", err)
				}
				return v
			}

			var iter value.Value
			var weakMatcher, weakInput weak.Pointer[value.Object]
			func() {
				iter = eval(tc.setup)
				r, s, ok := builtin.RegExpStringIteratorRefs(iter)
				if !ok {
					t.Fatal("expected RegExp String Iterator state")
				}
				if r == nil || s == nil {
					t.Fatalf("expected non-nil initial refs: r=%v s=%v", r, s)
				}
				weakMatcher = weak.Make(r)
				weakInput = weak.Make(s)

				var nextFn value.Value
				cx.Run(func() {
					nextFn = cx.GetV(iter, cx.Key(value.KeyNext))
				})
				for range tc.steps {
					if _, err := cx.HostCall(nextFn, iter, nil); err != nil {
						t.Fatalf("next failed: %v", err)
					}
				}
				// Overwrite legacy RegExp static input ($_) so only the iterator could retain the input string.
				eval(`/x/.exec("x")`)
			}()

			r, s, ok := builtin.RegExpStringIteratorRefs(iter)
			if !ok {
				t.Fatal("brand lost after exhaustion")
			}
			if r != nil || s != nil {
				t.Fatalf("exhausted iterator still holds refs: r=%v s=%v", r, s)
			}

			for range 20 {
				runtime.GC()
				if weakMatcher.Value() == nil && weakInput.Value() == nil {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if weakMatcher.Value() != nil {
				t.Error("cloned RegExp matcher was not collected while exhausted iterator stayed reachable")
			}
			if weakInput.Value() != nil {
				t.Error("input string was not collected while exhausted iterator stayed reachable")
			}

			// Calling next again on the exhausted iterator must still succeed and report done.
			var nextFn value.Value
			cx.Run(func() {
				nextFn = cx.GetV(iter, cx.Key(value.KeyNext))
			})
			res, err := cx.HostCall(nextFn, iter, nil)
			if err != nil {
				t.Fatalf("repeat next failed: %v", err)
			}
			var done bool
			var val value.Value
			cx.Run(func() {
				done = value.ToBoolean(cx.GetV(res, cx.Key(value.KeyDone)))
				val = cx.GetV(res, cx.Key(value.KeyValue))
			})
			if !done || !val.IsUndefined() {
				t.Fatalf("repeat next = {value: %v, done: %v}, want {value: undefined, done: true}", val, done)
			}
			runtime.KeepAlive(iter)
		})
	}
}

func TestRegExpReplaceGetSubstitutionBeforeOverflow(t *testing.T) {
	if testing.Short() || limits.SmallAddressSpace {
		t.Skip("allocates strings near MaxStringLength/2 (skipped in short or small address space mode)")
	}
	t.Cleanup(runtime.GC)

	half := wtf8.String(strings.Repeat("a", limits.MaxStringLength/2+2))
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	cx.Run(func() {
		cx.Set(cx.Global(), cx.KeyOfString("half"), cx.NewString(half))
	})
	script, err := cx.ParseScript(nil, "regexp_replace_subst_order.js", wtf8.String(`
		let step = 0;
		const rx = {
			flags: "g",
			exec() {
				step++;
				if (step === 1) {
					const m = ["a"];
					m.index = 0;
					m.groups = { a: half, b: "" };
					return m;
				}
				if (step === 2) {
					const m = ["a"];
					m.index = half.length;
					m.groups = {
						get a() { return "ok"; },
						get b() { throw new TypeError("boom"); },
					};
					return m;
				}
				return null;
			},
		};
		let errName = "";
		try {
			RegExp.prototype[Symbol.replace].call(rx, half + "a", "$<a>$<b>");
		} catch (e) {
			errName = e.name;
		}
		errName;
	`))
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	if got, want := string(v.String()), "TypeError"; got != want {
		t.Errorf("error name = %q, want %q", got, want)
	}
}

func TestRegExpReplaceCustomMatchAfterFastPathOverflow(t *testing.T) {
	if testing.Short() || limits.SmallAddressSpace {
		t.Skip("allocates strings near MaxStringLength/2 (skipped in short or small address space mode)")
	}
	t.Cleanup(runtime.GC)

	half := wtf8.String(strings.Repeat("x", limits.MaxStringLength/2+2))
	for _, tc := range []struct {
		name      string
		firstExec string
	}{
		{
			name:      "streaming_builtin_exec",
			firstExec: "RegExp.prototype.exec",
		},
		{
			name:      "non_streaming_undefined_exec",
			firstExec: "undefined",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			cx.Run(func() {
				cx.Set(cx.Global(), cx.KeyOfString("half"), cx.NewString(half))
			})
			script, err := cx.ParseScript(nil, "regexp_replace_custom_after_overflow.js", wtf8.String(`
				let step = 0;
				const rx = /a/g;
				Object.defineProperty(rx, "exec", {
					get() {
						step++;
						if (step === 1) {
							return `+tc.firstExec+`;
						}
						if (step === 2) {
							return () => ({
								0: "b",
								get index() {
									throw new TypeError("boom");
								},
							});
						}
						return () => null;
					},
				});
				let errName = "";
				try {
					RegExp.prototype[Symbol.replace].call(rx, half + "ab", half);
				} catch (e) {
					errName = e.name;
				}
				errName;
			`))
			if err != nil {
				t.Fatal(err)
			}
			v, _, err := script.ScriptEvaluation()
			if err != nil {
				t.Fatalf("ScriptEvaluation: %v", err)
			}
			if got, want := string(v.String()), "TypeError"; got != want {
				t.Errorf("error name = %q, want %q", got, want)
			}
		})
	}
}

func TestRegExpSplitFlagsLengthOverflow(t *testing.T) {
	if testing.Short() || limits.SmallAddressSpace {
		t.Skip("allocates a string of length MaxStringLength (skipped in short or small address space mode)")
	}
	t.Cleanup(runtime.GC)

	maxFlags := wtf8.String(strings.Repeat("g", limits.MaxStringLength))
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	cx.Run(func() {
		cx.Set(cx.Global(), cx.KeyOfString("maxFlags"), cx.NewString(maxFlags))
	})
	script, err := cx.ParseScript(nil, "regexp_split_flags.js", wtf8.String(`
		let errName = "";
		try {
			RegExp.prototype[Symbol.split].call({
				get flags() { return maxFlags; },
			}, "x");
		} catch (e) {
			errName = e.name;
		}
		errName;
	`))
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	if got, want := string(v.String()), "RangeError"; got != want {
		t.Errorf("error name = %q, want %q", got, want)
	}
}

func TestRegExpSplitMaxValueSliceLenDiscardAndUsed(t *testing.T) {
	prev := value.SetMaxValueSliceLen(4)
	defer value.SetMaxValueSliceLen(prev)

	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	script, err := cx.ParseScript(nil, "regexp_split_limit.js", wtf8.String(`
		function checkThrows(fn) {
			/initial/.exec("initial");
			try {
				fn();
				return false;
			} catch (e) {
				return e instanceof RangeError && RegExp.lastMatch === ",";
			}
		}
		// 5 pieces > limit 4: both used and discarded (expression-statement) must throw RangeError.
		const usedPlain = checkThrows(() => {
			const r = "a,b,c,d,e".split(/,/);
			return r;
		});
		const discardedPlain = checkThrows(() => {
			"a,b,c,d,e".split(/,/);
		});
		// Capture groups push result length over 4: "a,b,c" with /(,)/ -> ["a", ",", "b", ",", "c"] (len 5).
		const usedCapture = checkThrows(() => {
			const r = "a,b,c".split(/(,)/);
			return r;
		});
		const discardedCapture = checkThrows(() => {
			"a,b,c".split(/(,)/);
		});
		// Exactly 4 pieces fits within limit 4: neither used nor discarded throws.
		const exactUsed = "a,b,c,d".split(/,/).length === 4;
		let exactDiscarded = true;
		try {
			"a,b,c,d".split(/,/);
		} catch (e) {
			exactDiscarded = false;
		}
		usedPlain && discardedPlain && usedCapture && discardedCapture && exactUsed && exactDiscarded;
	`))
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	if !v.IsBool() || !value.ToBoolean(v) {
		t.Errorf("RegExp split MaxValueSliceLen check: got %v, want true", v)
	}
}

func TestRegExpHugeDuplicateNamedGroupsObject(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	huge := strings.Repeat("a", 2<<16)
	cx.Run(func() {
		cx.Set(cx.Global(), cx.KeyOfString("huge"), cx.NewString(wtf8.String(huge)))
	})

	script, err := cx.ParseScript(nil, "huge_dup_groups.js", wtf8.String(`
		const re = new RegExp("(?<" + huge + ">x)|(?<other>z)|(?<" + huge + ">y)");
		const m1 = re.exec("y");
		const m2 = re.exec("z");
		const keys1 = Object.keys(m1.groups);
		const keys2 = Object.keys(m2.groups);
		const rep = "y".replace(re, "$<" + huge + ">!");
		(
			m1.groups[huge] === "y" &&
			m1.groups.other === undefined &&
			keys1.length === 2 && keys1[0] === huge && keys1[1] === "other" &&
			m2.groups[huge] === undefined &&
			m2.groups.other === "z" &&
			keys2.length === 2 && keys2[0] === huge && keys2[1] === "other" &&
			rep === "y!"
		);
	`))
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	if !v.IsBool() || !value.ToBoolean(v) {
		t.Errorf("huge duplicate named groups check: got %v, want true", v)
	}
}

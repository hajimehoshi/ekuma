// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/element"
	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestLockedRunsMaxInt(t *testing.T) {
	type bounds struct {
		i int
		j int
	}

	const tail = 5
	cases := []struct {
		name     string
		start    int
		end      int
		backward bool
		want     []bounds
	}{
		{
			name:     "short_forward_at_maxint",
			start:    math.MaxInt - tail,
			end:      math.MaxInt,
			backward: false,
			want: []bounds{
				{
					i: math.MaxInt - tail,
					j: math.MaxInt,
				},
			},
		},
		{
			name:     "partial_last_run_forward_at_maxint",
			start:    math.MaxInt - poll.Interval - tail,
			end:      math.MaxInt,
			backward: false,
			want: []bounds{
				{
					i: math.MaxInt - poll.Interval - tail,
					j: math.MaxInt - tail,
				},
				{
					i: math.MaxInt - tail,
					j: math.MaxInt,
				},
			},
		},
		{
			name:     "partial_last_run_backward_at_maxint",
			start:    math.MaxInt - poll.Interval - tail,
			end:      math.MaxInt,
			backward: true,
			want: []bounds{
				{
					i: math.MaxInt - poll.Interval,
					j: math.MaxInt,
				},
				{
					i: math.MaxInt - poll.Interval - tail,
					j: math.MaxInt - poll.Interval,
				},
			},
		},
	}

	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	buf := cx.NewArrayBufferObject(cx.Intrinsic(value.IntrinsicArrayBufferPrototype), 1, -1, false)
	taObj := cx.NewTypedArrayObject(cx.Intrinsic(engine.TypedArrayPrototypeIntrinsic(element.Uint8)), element.Uint8, buf, 0, 1)
	ta := value.TypedArrayData(value.ObjectValue(taObj))
	if ta == nil {
		t.Fatal("failed to construct TypedArray")
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []bounds
			const maxCalls = 8
			builtin.LockedRuns(cx, ta, tc.start, tc.end, tc.backward, func(_ []byte, i, j int) bool {
				got = append(got, bounds{
					i: i,
					j: j,
				})
				return len(got) < maxCalls
			})
			if !slices.Equal(got, tc.want) {
				t.Errorf("LockedRuns(%d, %d, backward=%v) = %v, want %v", tc.start, tc.end, tc.backward, got, tc.want)
			}
		})
	}
}

func TestLockedRunsEarlyExitAndPoll(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	buf := cx.NewArrayBufferObject(cx.Intrinsic(value.IntrinsicArrayBufferPrototype), 1, -1, false)
	taObj := cx.NewTypedArrayObject(cx.Intrinsic(engine.TypedArrayPrototypeIntrinsic(element.Uint8)), element.Uint8, buf, 0, 1)
	ta := value.TypedArrayData(value.ObjectValue(taObj))
	if ta == nil {
		t.Fatal("failed to construct TypedArray")
	}

	start := math.MaxInt - poll.Interval - 5
	end := math.MaxInt

	// Early exit stops after the first run without entering the second.
	var calls int
	builtin.LockedRuns(cx, ta, start, end, false, func(_ []byte, i, j int) bool {
		calls++
		return false
	})
	if calls != 1 {
		t.Errorf("early exit calls = %d, want 1", calls)
	}

	// Interrupting during the first run stops at the poll before the second run.
	cause := errors.New("lockedruns-stop")
	var pollCalls int
	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				if sig, ok := r.(*value.InterruptSignal); ok {
					err = sig.Cause
					return
				}
				panic(r)
			}
		}()
		builtin.LockedRuns(cx, ta, start, end, false, func(_ []byte, i, j int) bool {
			pollCalls++
			if pollCalls == 1 {
				cx.Interrupt(cause)
			}
			return pollCalls < 8
		})
		return nil
	}()
	if pollCalls != 1 {
		t.Errorf("interrupted calls = %d, want 1", pollCalls)
	}
	if !errors.Is(err, cause) {
		t.Errorf("interrupt error = %v, want %v", err, cause)
	}
}

func TestInitializeTypedArrayFromTypedArrayCheckOrder(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	prev := limits.SetBufferLength(64)
	defer limits.SetBufferLength(prev)
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{
			name: "buffer limit before content type",
			src:  `try { new BigInt64Array(new Uint8Array(16)); "none"; } catch (e) { e.name; }`,
			want: "RangeError",
		},
		{
			name: "content type within buffer limit",
			src:  `try { new BigInt64Array(new Uint8Array(8)); "none"; } catch (e) { e.name; }`,
			want: "TypeError",
		},
		{
			name: "ArrayBuffer respects unified buffer limit",
			src:  `try { new ArrayBuffer(65); "none"; } catch (e) { e.name; }`,
			want: "RangeError",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script, err := cx.ParseScript(nil, "typedarray_order.js", wtf8.String(tc.src))
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			v, _, err := script.ScriptEvaluation()
			if err != nil {
				t.Fatalf("ScriptEvaluation: %v", err)
			}
			if got := string(v.String()); got != tc.want {
				t.Errorf("error name = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCheckSortScratchRespectsBufferLimit(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	script, err := cx.ParseScript(nil, "sort_setup.js", `globalThis.ta = new Int32Array(new SharedArrayBuffer(128));`)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	if _, _, err := script.ScriptEvaluation(); err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	prev := limits.SetBufferLength(64)
	defer limits.SetBufferLength(prev)
	sortScript, err := cx.ParseScript(nil, "sort_check.js", `try { globalThis.ta.sort(); "none"; } catch (e) { e.name; }`)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	v, _, err := sortScript.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	if got := string(v.String()); got != "RangeError" {
		t.Errorf("sort error = %q, want RangeError", got)
	}
}

func TestJoinBuilderOverflowIndex(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	prev := limits.SetStringLength(5)
	defer limits.SetStringLength(prev)
	// With limit=5 and sep=",", 7 elements need 6 separators (>5), entering overflow-counting mode.
	// Index 0 ("ab", len 2) -> index 1 (+","+"cd", len 5) -> index 2 (+"," -> len 6 > 5 throws before reading index 2).
	script, err := cx.ParseScript(nil, "join_overflow.js", `
		let seen = [];
		const arr = {
			length: 7,
			get 0() { seen.push(0); return "ab"; },
			get 1() { seen.push(1); return "cd"; },
			get 2() { seen.push(2); return "ef"; },
		};
		let errName = "none";
		try { Array.prototype.join.call(arr, ","); } catch (e) { errName = e.name; }
		errName === "RangeError" ? seen.join("-") : errName;
	`)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	v, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	if got := string(v.String()); got != "0-1" {
		t.Errorf("join overflow result = %q, want 0-1 (with RangeError)", got)
	}
}

func TestCountingSort16AllocPoll(t *testing.T) {
	setupSrc := `
		const ta = new Uint16Array(4096);
		for (let i = 0; i < ta.length; i++) ta[i] = ta.length - i;
	`
	sortSrc := `ta.sort(); ta[0] === 1 && ta[ta.length - 1] === ta.length;`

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
		script, err := cx.ParseScript(nil, "sort.js", wtf8.String(sortSrc))
		if err != nil {
			t.Fatalf("ParseScript(sort): %v", err)
		}
		var v value.Value
		polls, _ := host.RunWithPollWatchdog(0, nil, nil, func() {
			v, _, err = script.ScriptEvaluation()
		})
		if err != nil {
			t.Errorf("sort error: %v", err)
		}
		if !v.IsBool() || !value.ToBoolean(v) {
			t.Errorf("sort result = %v, want true", v)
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
		script, err := cx.ParseScript(nil, "sort.js", wtf8.String(sortSrc))
		if err != nil {
			t.Fatalf("ParseScript(sort): %v", err)
		}
		cause := errors.New("countingSort16 poll budget")
		polls, _ := host.RunWithPollWatchdog(1, cause, nil, func() {
			_, _, err = script.ScriptEvaluation()
		})
		if !errors.Is(err, cause) {
			t.Errorf("sort error = %v (polls=%d), want %v", err, polls, cause)
		}
	})
}

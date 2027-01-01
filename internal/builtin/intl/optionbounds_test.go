// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2027 Hajime Hoshi

package intl_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/builtin/intl"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	_ "github.com/hajimehoshi/ekuma/intl"
)

func TestIntlOversizedUnitAndCalendarRejected(t *testing.T) {
	t.Parallel()

	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	script, err := cx.ParseScript(nil, "test.js", `
		(function(longUnit, longCal) {
			let unitThrew = false;
			try {
				new Intl.NumberFormat("en", { style: "unit", unit: longUnit });
			} catch (e) {
				unitThrew = e instanceof RangeError;
			}
			let calThrew = false;
			try {
				new Intl.DateTimeFormat("en", { calendar: longCal });
			} catch (e) {
				calThrew = e instanceof RangeError;
			}
			return unitThrew && calThrew ? "ok" : "fail";
		})
	`)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	fnVal, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}

	longUnit := cx.NewString(wtf8.FromASCII(strings.Repeat("a", 1<<18) + "-per-meter"))
	longCal := cx.NewString(wtf8.FromASCII(strings.Repeat("a", 1<<18)))
	res, err := cx.HostCall(fnVal, value.Undefined, []value.Value{longUnit, longCal})
	if err != nil {
		t.Fatalf("HostCall: %v", err)
	}
	if !res.IsString() || res.String() != "ok" {
		t.Errorf("oversized unit/calendar rejection = %v, want ok", res)
	}
}

func TestIntlLocaleKeywordMergePolls(t *testing.T) {
	t.Parallel()

	cause := errors.New("locale-keyword-merge-stop")
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)

	// Build a valid BCP 47 tag with many distinct -u- keywords.
	var sb strings.Builder
	sb.WriteString("en-u")
	for a := byte('a'); a <= 'z'; a++ {
		for b := byte('a'); b <= 'z'; b++ {
			sb.WriteByte('-')
			sb.WriteByte(a)
			sb.WriteByte(b)
			sb.WriteString("-true")
		}
	}
	tagStr := sb.String()

	script, err := cx.ParseScript(nil, "locale.js", `
		(function(tag) {
			return new Intl.Locale(tag, { calendar: "gregory", hourCycle: "h23" }).calendar;
		})
	`)
	if err != nil {
		t.Fatalf("ParseScript: %v", err)
	}
	fnVal, _, err := script.ScriptEvaluation()
	if err != nil {
		t.Fatalf("ScriptEvaluation: %v", err)
	}
	tagVal := cx.NewString(wtf8.FromASCII(tagStr))

	// Normal execution succeeds and merges the option keywords.
	res, err := cx.HostCall(fnVal, value.Undefined, []value.Value{tagVal})
	if err != nil {
		t.Fatalf("HostCall: %v", err)
	}
	if !res.IsString() || res.String() != "gregory" {
		t.Errorf("calendar = %v, want gregory", res)
	}

	// Pre-interrupted context stops cleanly during keyword merge.
	runFn := cx.NewFunction("run", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
		cx.Interrupt(cause)
		return cx.Call(fnVal.Object(), value.Undefined, tagVal)
	})
	if _, err := cx.HostCall(runFn, value.Undefined, nil); !errors.Is(err, cause) {
		t.Errorf("interrupted Intl.Locale error = %v, want %v", err, cause)
	}
}

func TestASCIILowerResidualWorkPolls(t *testing.T) {
	t.Parallel()

	const chunk = 1024
	const iters = poll.Interval/chunk + 8
	cases := []struct {
		name  string
		input string
	}{
		{
			name:  "non-ASCII early exit",
			input: strings.Repeat("a", chunk-1) + "\u00e9",
		},
		{
			name:  "all lowercase ASCII",
			input: strings.Repeat("a", chunk),
		},
		{
			name:  "uppercase ASCII",
			input: "A" + strings.Repeat("a", chunk-1),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cause := errors.New("ascii-lower-stop")
			cx, _ := engine.NewExecutionContext(nil)
			runFn := cx.NewFunction("run", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
				cx.Interrupt(cause)
				for range iters {
					_, _ = intl.ASCIILowerForTest(cx, tc.input)
				}
				return value.Undefined
			})
			if _, err := cx.HostCall(runFn, value.Undefined, nil); !errors.Is(err, cause) {
				t.Errorf("repeated sub-interval asciiLower(%s) error = %v, want %v", tc.name, err, cause)
			}
		})
	}
}

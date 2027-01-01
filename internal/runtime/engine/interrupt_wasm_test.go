// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

// TestInterruptBuiltinFromGoroutine checks that a call of a built-in function that checks for an
// interruption only a few times lets another goroutine interrupt it, as goroutines on wasm
// rely on cooperative scheduling.
func TestInterruptBuiltinFromGoroutine(t *testing.T) {
	cx := newTestContext(t)
	// Object.values checks for an interruption every poll.Interval properties.
	n := strconv.Itoa(4 * poll.Interval)
	if _, err := runScript(cx, "setup", `var o = {}; for (let i = 0; i < `+n+`; i++) o["k" + i] = i;`); err != nil {
		t.Fatalf("runScript: %v", err)
	}
	go cx.Interrupt(nil)
	_, err := runScript(cx, "values", `Object.values(o)`)
	if _, ok := errors.AsType[*engine.InterruptedError](err); !ok {
		t.Errorf("got %v, want *engine.InterruptedError", err)
	}
}

// TestInterruptStraightLineFromGoroutine checks that straight-line OpJump poll checkpoints
// yield cooperatively on wasm across all execution tiers rather than waiting for 4096 ticks.
func TestInterruptStraightLineFromGoroutine(t *testing.T) {
	for _, tc := range []struct {
		name string
		tier uint8
		src  string
	}{
		{
			name: "default",
			tier: engine.ExecTierDefault,
			src:  "var x = 0;\n" + strings.Repeat("x = x + 1;\n", 12000),
		},
		{
			name: "quiet",
			tier: engine.ExecTierQuiet,
			src:  "var x = 0n;\n" + strings.Repeat("x = x + 1n;\n", 12000),
		},
		{
			name: "slow",
			tier: engine.ExecTierSlow,
			src:  "var x = 0;\n" + strings.Repeat("x = x + 1;\n", 12000),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cx := newTestContext(t)
			engine.SetExecTier(cx, tc.tier)
			go cx.Interrupt(nil)
			_, err := runScript(cx, "straightline-"+tc.name, tc.src)
			if _, ok := errors.AsType[*engine.InterruptedError](err); !ok {
				t.Errorf("tier %s: got %v, want *engine.InterruptedError", tc.name, err)
			}
		})
	}
}

// TestInterruptLongFunctionReturnFromGoroutine checks that returning from a long function
// yields cooperatively on wasm rather than waiting for 4096 returns.
func TestInterruptLongFunctionReturnFromGoroutine(t *testing.T) {
	cx := newTestContext(t)
	src := `function f(n) {
		var x = 0;
		if (n > 0) f(n - 1);
		` + strings.Repeat("x++;", heap.PollReturnCodeLen) + `
	}
	f(16);`
	go cx.Interrupt(nil)
	_, err := runScript(cx, "long-return", src)
	if _, ok := errors.AsType[*engine.InterruptedError](err); !ok {
		t.Errorf("got %v, want *engine.InterruptedError", err)
	}
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package intl_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	_ "github.com/hajimehoshi/ekuma/intl"
)

func TestToLocaleLowerCaseCombiningMarkLookaheadInterrupt(t *testing.T) {
	cause := errors.New("combining-lookahead-stop")
	for _, loc := range []string{"tr", "lt"} {
		t.Run(loc, func(t *testing.T) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			script, err := cx.ParseScript(nil, "get.js", `String.prototype.toLocaleLowerCase`)
			if err != nil {
				t.Fatalf("ParseScript: %v", err)
			}
			toLocaleLowerCaseVal, _, err := script.ScriptEvaluation()
			if err != nil {
				t.Fatalf("ScriptEvaluation: %v", err)
			}
			toLocaleLowerCase := toLocaleLowerCaseVal.Object()
			// Warm the locale cache so the timed call goes straight into the combining-mark scan.
			if _, err := cx.HostCall(toLocaleLowerCaseVal, cx.NewString("I"), []value.Value{cx.NewString(wtf8.String(loc))}); err != nil {
				t.Fatalf("warmup toLocaleLowerCase(%q): %v", loc, err)
			}
			input := cx.NewString(wtf8.String("I" + strings.Repeat("\u0323", 1<<15)))
			locVal := cx.NewString(wtf8.String(loc))
			fn := cx.NewFunction("run", func(cx *engine.ExecutionContext, _ value.Value, _ []value.Value) value.Value {
				cx.Interrupt(cause)
				return cx.Call(toLocaleLowerCase, input, locVal)
			})
			_, err = cx.HostCall(fn, value.Undefined, nil)
			if !errors.Is(err, cause) {
				t.Errorf("toLocaleLowerCase(%q) error = %v, want %v", loc, err, cause)
			}
		})
	}
}

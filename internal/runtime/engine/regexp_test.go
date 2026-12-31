// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
)

func TestRegExpFlagsStringCachedLengthGate(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	flags := regexp.FlagGlobal | regexp.FlagIgnoreCase

	// Populate the per-realm flags string cache.
	got := cx.RegExpFlagsString(flags)
	if string(got.String()) != "gi" {
		t.Fatalf("RegExpFlagsString(gi) = %q, want %q", got.String(), "gi")
	}

	prev := limits.SetStringLength(1)
	defer limits.SetStringLength(prev)

	// A 1-byte flags string still fits under the tightened limit.
	if s := cx.RegExpFlagsString(regexp.FlagGlobal); string(s.String()) != "g" {
		t.Errorf("RegExpFlagsString(g) = %q, want %q", s.String(), "g")
	}

	// Returning the cached 2-byte "gi" string must still enforce limits.StringLength().
	var threw bool
	func() {
		defer func() {
			if r := recover(); r != nil {
				threw = true
			}
		}()
		_ = cx.RegExpFlagsString(flags)
	}()
	if !threw {
		t.Error("RegExpFlagsString did not throw on cached value exceeding limits.StringLength()")
	}
}

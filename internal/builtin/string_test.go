// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/builtin"
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestReplacementCapacity(t *testing.T) {
	if got := builtin.ReplacementCapacity(5, 3, 0, 2); got != 0 {
		t.Errorf("capacity for a negative estimate = %d, want 0", got)
	}
	if got := builtin.ReplacementCapacity(storage.MaxStringLength-2, 1, 2, 2); got != storage.MaxStringLength {
		t.Errorf("capacity at the limit = %d, want %d", got, storage.MaxStringLength)
	}
	if got := builtin.ReplacementCapacity(storage.MaxStringLength-1, 1, 2, 2); got != 0 {
		t.Errorf("capacity above the limit = %d, want 0", got)
	}
}

func TestStringHTMLEscaping(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	s, err := cx.ParseScript("html.js", wtf8.String(`"hi".anchor('a"b"c')`))
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := s.ScriptEvaluation()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v.Str(), wtf8.String(`<a name="a&quot;b&quot;c">hi</a>`); got != want {
		t.Errorf("anchor = %q, want %q", got, want)
	}
}

func TestApplyUntrustedLengthThrowsWithoutLargeAllocation(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	s, err := cx.ParseScript("apply.js", wtf8.String(`
		let caught;
		try {
			(function() {}).apply(null, {
				length: 1 << 24,
				get 0() { throw "boom"; },
			});
		} catch (e) {
			caught = e;
		}
		caught;
	`))
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := s.ScriptEvaluation()
	if err != nil {
		t.Fatal(err)
	}
	if got := v.Str(); got != "boom" {
		t.Errorf("caught = %q, want \"boom\"", got)
	}
}

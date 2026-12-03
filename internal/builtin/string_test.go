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

func TestStringPadAndCaseShortStrings(t *testing.T) {
	cx, _ := engine.NewExecutionContext(nil)
	builtin.Install(cx)
	s, err := cx.ParseScript("pad_case.js", wtf8.String(`
		[
			"42".padStart(16, "0"),
			"42".padStart(16, "01"),
			"42".padStart(16, "012"),
			"42".padEnd(16, "012"),
			"42".padStart(16, "é"),
			"é".toUpperCase(),
			"É".toLowerCase(),
			"ß".toUpperCase(),
		].join("|");
	`))
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := s.ScriptEvaluation()
	if err != nil {
		t.Fatal(err)
	}
	want := "0000000000000042|0101010101010142|0120120120120142|4201201201201201|éééééééééééééé42|É|é|SS"
	if got := string(v.Str()); got != want {
		t.Errorf("pad/case:\ngot  %q\nwant %q", got, want)
	}
}

func BenchmarkStringPadAndCase(b *testing.B) {
	for _, tc := range []struct {
		name  string
		setup string
		src   string
	}{
		{
			name: "PadStartZeroLiteral",
			src:  `"42".padStart(16, "0")`,
		},
		{
			name:  "PadStartShortFill",
			setup: `var s = String.fromCharCode(52, 50); var fill = String.fromCharCode(48, 49);`,
			src:   `s.padStart(16, fill)`,
		},
		{
			name:  "PadStartShortFillRemainder",
			setup: `var s = String.fromCharCode(52, 50); var fill = String.fromCharCode(48, 49, 50);`,
			src:   `s.padStart(16, fill)`,
		},
		{
			name: "ToUpperCaseNonASCIILiteral",
			src:  `"é".toUpperCase()`,
		},
		{
			name:  "ToUpperCaseNonASCIIShort",
			setup: `var s = String.fromCharCode(0xe9);`,
			src:   `s.toUpperCase()`,
		},
		{
			name:  "ToLowerCaseNonASCIIShort",
			setup: `var s = String.fromCharCode(0xc9);`,
			src:   `s.toLowerCase()`,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cx, _ := engine.NewExecutionContext(nil)
			builtin.Install(cx)
			if tc.setup != "" {
				setup, err := cx.ParseScript("setup.js", wtf8.String(tc.setup))
				if err != nil {
					b.Fatal(err)
				}
				if _, _, err := setup.ScriptEvaluation(); err != nil {
					b.Fatal(err)
				}
			}
			fnScript, err := cx.ParseScript("bench.js", wtf8.String(`(function() { return `+tc.src+`; })`))
			if err != nil {
				b.Fatal(err)
			}
			fnVal, _, err := fnScript.ScriptEvaluation()
			if err != nil {
				b.Fatal(err)
			}
			fnObj := fnVal.Object()
			b.ReportAllocs()
			for b.Loop() {
				_ = cx.Call(fnObj, storage.Undefined)
			}
		})
	}
}

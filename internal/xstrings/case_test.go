// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package xstrings_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/xstrings"
)

func TestToLowerCasePollsFinalSigmaContext(t *testing.T) {
	marks := strings.Repeat("́", 1<<16)
	for _, tc := range []struct {
		s    string
		want string
	}{
		{
			// The sigma is final: case-ignorable characters follow it up to the end.
			s:    "AΣ" + marks,
			want: "ς",
		},
		{
			// The context of the mapped part reaches past its end.
			s:    "AΣ" + marks + "B",
			want: "σ",
		},
	} {
		polls := 0
		// Only the sigma is mapped, so the polls come from reading its context.
		got := xstrings.ToLowerCase(poll.Func(func() { polls++ }), unicodeversion.Default(), tc.s, 1, 3)
		if got != tc.want {
			t.Errorf("ToLowerCase(%q...) = %q, want %q", tc.s[:3], got, tc.want)
		}
		if polls == 0 {
			t.Errorf("ToLowerCase(%q...): no polls while reading a long context", tc.s[:3])
		}
	}
}

func TestCaseVersionDifferences(t *testing.T) {
	// U+0277 (LATIN SMALL LETTER CLOSED OMEGA) gained uppercase U+A7DD in Unicode 18.0.0.
	if got := xstrings.ToUpperCase(nil, unicodeversion.V17_0_0, "\u0277"); got != "\u0277" {
		t.Errorf("ToUpperCase(17.0.0, U+0277) = %+q, want %+q", got, "\u0277")
	}
	if got := xstrings.ToUpperCase(nil, unicodeversion.V18_0_0, "\u0277"); got != "\ua7dd" {
		t.Errorf("ToUpperCase(18.0.0, U+0277) = %+q, want %+q", got, "\ua7dd")
	}
	if got := xstrings.ToUpperCaseBacked(nil, unicodeversion.V18_0_0, "\u0277").Str; got != "\ua7dd" {
		t.Errorf("ToUpperCaseBacked(18.0.0, U+0277) = %+q, want %+q", got, "\ua7dd")
	}

	// U+A7DD (LATIN CAPITAL LETTER CLOSED OMEGA) maps to U+0277 in Unicode 18.0.0 only.
	const capOmega = "\ua7dd"
	if got := xstrings.ToLowerCase(nil, unicodeversion.V17_0_0, capOmega, 0, len(capOmega)); got != capOmega {
		t.Errorf("ToLowerCase(17.0.0, U+A7DD) = %+q, want %+q", got, capOmega)
	}
	if got := xstrings.ToLowerCase(nil, unicodeversion.V18_0_0, capOmega, 0, len(capOmega)); got != "\u0277" {
		t.Errorf("ToLowerCase(18.0.0, U+A7DD) = %+q, want %+q", got, "\u0277")
	}
	if got := xstrings.ToLowerCaseBacked(nil, unicodeversion.V18_0_0, capOmega, 0, len(capOmega)).Str; got != "\u0277" {
		t.Errorf("ToLowerCaseBacked(18.0.0, U+A7DD) = %+q, want %+q", got, "\u0277")
	}

	// U+A7DD is Cased in Unicode 18.0.0, not in 17.0.0.
	if xstrings.EndsWithCasedLetter(nil, unicodeversion.V17_0_0, capOmega) {
		t.Error("EndsWithCasedLetter(17.0.0, U+A7DD) = true, want false")
	}
	if !xstrings.EndsWithCasedLetter(nil, unicodeversion.V18_0_0, capOmega) {
		t.Error("EndsWithCasedLetter(18.0.0, U+A7DD) = false, want true")
	}
	if xstrings.StartsWithCasedLetter(nil, unicodeversion.V17_0_0, capOmega) {
		t.Error("StartsWithCasedLetter(17.0.0, U+A7DD) = true, want false")
	}
	if !xstrings.StartsWithCasedLetter(nil, unicodeversion.V18_0_0, capOmega) {
		t.Error("StartsWithCasedLetter(18.0.0, U+A7DD) = false, want true")
	}

	// U+05C8 is Case_Ignorable in Unicode 18.0.0, so Final_Sigma sees the preceding 'A' in 18.0.0 only.
	const finalSigmaInput = "A\u05c8Σ"
	if got := xstrings.ToLowerCase(nil, unicodeversion.V17_0_0, finalSigmaInput, 0, len(finalSigmaInput)); got != "a\u05c8σ" {
		t.Errorf("ToLowerCase(17.0.0, %+q) = %+q, want %+q", finalSigmaInput, got, "a\u05c8σ")
	}
	if got := xstrings.ToLowerCase(nil, unicodeversion.V18_0_0, finalSigmaInput, 0, len(finalSigmaInput)); got != "a\u05c8ς" {
		t.Errorf("ToLowerCase(18.0.0, %+q) = %+q, want %+q", finalSigmaInput, got, "a\u05c8ς")
	}
}

type workRecordingPoller struct {
	polls   int
	charged int
}

func (p *workRecordingPoller) Poll() {
	p.polls++
}

func (p *workRecordingPoller) ChargeAlloc(bytes int) {
	p.charged += bytes
}

func TestCasedLetterResidualWork(t *testing.T) {
	const (
		steps = 4000
		calls = 32
	)
	marks := strings.Repeat("\u0301", steps)
	ver := unicodeversion.Default()

	for _, tc := range []struct {
		name string
		call func(p poll.Poller) bool
		want bool
	}{
		{
			name: "EndsWithCasedLetter early return",
			call: func(p poll.Poller) bool { return xstrings.EndsWithCasedLetter(p, ver, "A"+marks) },
			want: true,
		},
		{
			name: "EndsWithCasedLetter fallthrough",
			call: func(p poll.Poller) bool { return xstrings.EndsWithCasedLetter(p, ver, marks) },
			want: false,
		},
		{
			name: "StartsWithCasedLetter early return",
			call: func(p poll.Poller) bool { return xstrings.StartsWithCasedLetter(p, ver, marks+"A") },
			want: true,
		},
		{
			name: "StartsWithCasedLetter fallthrough",
			call: func(p poll.Poller) bool { return xstrings.StartsWithCasedLetter(p, ver, marks) },
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p workRecordingPoller
			for range calls {
				if got := tc.call(&p); got != tc.want {
					t.Errorf("got %v, want %v", got, tc.want)
				}
			}
			if p.charged < calls*steps {
				t.Errorf("charged = %d, want >= %d (poll.Interval=%d)", p.charged, calls*steps, poll.Interval)
			}
		})
	}
}

func TestMapCaseSubThresholdChargesAlloc(t *testing.T) {
	in := strings.Repeat("a", poll.WorkThreshold/2)
	ver := unicodeversion.Default()
	var p workRecordingPoller
	const calls = 200
	for range calls {
		got := xstrings.ToUpperCase(&p, ver, in)
		if len(got) != len(in) || got[0] != 'A' {
			t.Fatalf("ToUpperCase len=%d, want %d", len(got), len(in))
		}
	}
	if p.charged < calls*len(in) {
		t.Errorf("charged = %d, want >= %d", p.charged, calls*len(in))
	}
}

func TestCaseSubIntervalWorkCharging(t *testing.T) {
	const (
		n    = 8 * 1024
		reps = poll.Interval/n + 2
	)
	ver := unicodeversion.Default()
	lower := strings.Repeat("a", n)
	upper := strings.Repeat("A", n)
	marks := strings.Repeat("\u0301", n)

	for _, tc := range []struct {
		name string
		run  func(p poll.Poller)
	}{
		{
			name: "ToUpperCase_identity",
			run: func(p poll.Poller) {
				if got := xstrings.ToUpperCase(p, ver, upper); got != upper {
					t.Error("ToUpperCase identity mismatch")
				}
			},
		},
		{
			name: "ToUpperCase_transform",
			run: func(p poll.Poller) {
				if got := xstrings.ToUpperCase(p, ver, lower); len(got) != n || got[0] != 'A' {
					t.Errorf("ToUpperCase transform len=%d", len(got))
				}
			},
		},
		{
			name: "ToLowerCase_identity",
			run: func(p poll.Poller) {
				if got := xstrings.ToLowerCase(p, ver, lower, 0, len(lower)); got != lower {
					t.Error("ToLowerCase identity mismatch")
				}
			},
		},
		{
			name: "ToLowerCase_transform",
			run: func(p poll.Poller) {
				if got := xstrings.ToLowerCase(p, ver, upper, 0, len(upper)); len(got) != n || got[0] != 'a' {
					t.Errorf("ToLowerCase transform len=%d", len(got))
				}
			},
		},
		{
			name: "StartsWithCasedLetter",
			run: func(p poll.Poller) {
				if !xstrings.StartsWithCasedLetter(p, ver, marks+"A") {
					t.Error("StartsWithCasedLetter = false, want true")
				}
			},
		},
		{
			name: "EndsWithCasedLetter",
			run: func(p poll.Poller) {
				if !xstrings.EndsWithCasedLetter(p, ver, "A"+marks) {
					t.Error("EndsWithCasedLetter = false, want true")
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p workDebtPoller
			for range reps {
				tc.run(&p)
			}
			if p.polls == 0 {
				t.Errorf("%s: polls = 0 after %d sub-interval calls, want > 0", tc.name, reps)
			}
		})
	}
}

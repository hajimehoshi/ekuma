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
		got := xstrings.ToLowerCase(poll.Func(func() { polls++ }), tc.s, 1, 3)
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
	if got := xstrings.ToUpperCaseVersion(nil, unicodeversion.V17_0_0, "\u0277"); got != "\u0277" {
		t.Errorf("ToUpperCaseVersion(17.0.0, U+0277) = %+q, want %+q", got, "\u0277")
	}
	if got := xstrings.ToUpperCaseVersion(nil, unicodeversion.V18_0_0, "\u0277"); got != "\ua7dd" {
		t.Errorf("ToUpperCaseVersion(18.0.0, U+0277) = %+q, want %+q", got, "\ua7dd")
	}
	if got := xstrings.ToUpperCaseBackedVersion(nil, unicodeversion.V18_0_0, "\u0277").Str; got != "\ua7dd" {
		t.Errorf("ToUpperCaseBackedVersion(18.0.0, U+0277) = %+q, want %+q", got, "\ua7dd")
	}

	// U+A7DD (LATIN CAPITAL LETTER CLOSED OMEGA) maps to U+0277 in Unicode 18.0.0 only.
	const capOmega = "\ua7dd"
	if got := xstrings.ToLowerCaseVersion(nil, unicodeversion.V17_0_0, capOmega, 0, len(capOmega)); got != capOmega {
		t.Errorf("ToLowerCaseVersion(17.0.0, U+A7DD) = %+q, want %+q", got, capOmega)
	}
	if got := xstrings.ToLowerCaseVersion(nil, unicodeversion.V18_0_0, capOmega, 0, len(capOmega)); got != "\u0277" {
		t.Errorf("ToLowerCaseVersion(18.0.0, U+A7DD) = %+q, want %+q", got, "\u0277")
	}
	if got := xstrings.ToLowerCaseBackedVersion(nil, unicodeversion.V18_0_0, capOmega, 0, len(capOmega)).Str; got != "\u0277" {
		t.Errorf("ToLowerCaseBackedVersion(18.0.0, U+A7DD) = %+q, want %+q", got, "\u0277")
	}

	// U+A7DD is Cased in Unicode 18.0.0, not in 17.0.0.
	if xstrings.EndsWithCasedLetterVersion(nil, unicodeversion.V17_0_0, capOmega) {
		t.Error("EndsWithCasedLetterVersion(17.0.0, U+A7DD) = true, want false")
	}
	if !xstrings.EndsWithCasedLetterVersion(nil, unicodeversion.V18_0_0, capOmega) {
		t.Error("EndsWithCasedLetterVersion(18.0.0, U+A7DD) = false, want true")
	}
	if xstrings.StartsWithCasedLetterVersion(nil, unicodeversion.V17_0_0, capOmega) {
		t.Error("StartsWithCasedLetterVersion(17.0.0, U+A7DD) = true, want false")
	}
	if !xstrings.StartsWithCasedLetterVersion(nil, unicodeversion.V18_0_0, capOmega) {
		t.Error("StartsWithCasedLetterVersion(18.0.0, U+A7DD) = false, want true")
	}

	// U+05C8 is Case_Ignorable in Unicode 18.0.0, so Final_Sigma sees the preceding 'A' in 18.0.0 only.
	const finalSigmaInput = "A\u05c8Σ"
	if got := xstrings.ToLowerCaseVersion(nil, unicodeversion.V17_0_0, finalSigmaInput, 0, len(finalSigmaInput)); got != "a\u05c8σ" {
		t.Errorf("ToLowerCaseVersion(17.0.0, %+q) = %+q, want %+q", finalSigmaInput, got, "a\u05c8σ")
	}
	if got := xstrings.ToLowerCaseVersion(nil, unicodeversion.V18_0_0, finalSigmaInput, 0, len(finalSigmaInput)); got != "a\u05c8ς" {
		t.Errorf("ToLowerCaseVersion(18.0.0, %+q) = %+q, want %+q", finalSigmaInput, got, "a\u05c8ς")
	}
}

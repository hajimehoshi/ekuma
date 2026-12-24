// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

func TestVersionPropertyDifferences(t *testing.T) {
	v17 := unicodeversion.V17_0_0
	v18 := unicodeversion.V18_0_0

	matchCases := []struct {
		name    string
		pattern wtf8.String
		flags   regexp.Flags
		input   wtf8.String
		want17  bool
		want18  bool
	}{
		{
			name:    "newly assigned code point",
			pattern: `^\p{Assigned}$`,
			flags:   regexp.FlagUnicode,
			input:   wtf8.String(string(rune(0x0558))),
			want17:  false,
			want18:  true,
		},
		{
			name:    "Script_Extensions change",
			pattern: `^\p{scx=Devanagari}$`,
			flags:   regexp.FlagUnicode,
			input:   wtf8.String(string(rune(0x1CF5))),
			want17:  true,
			want18:  false,
		},
		{
			name:    "BMP case folding in Unicode mode",
			pattern: "^\u0277$",
			flags:   regexp.FlagIgnoreCase | regexp.FlagUnicode,
			input:   wtf8.String("\uA7DD"),
			want17:  false,
			want18:  true,
		},
		{
			name:    "supplementary case folding in Unicode mode",
			pattern: "^\U0001DF41$",
			flags:   regexp.FlagIgnoreCase | regexp.FlagUnicode,
			input:   wtf8.String("\U0001DF40"),
			want17:  false,
			want18:  true,
		},
		{
			name:    "canonUCS2 in non-Unicode ignoreCase mode",
			pattern: "^\u0277$",
			flags:   regexp.FlagIgnoreCase,
			input:   wtf8.String("\uA7DD"),
			want17:  false,
			want18:  true,
		},
		{
			name:    "canonUCS2 backreference in non-Unicode ignoreCase mode",
			pattern: "^(\u0277)\\1$",
			flags:   regexp.FlagIgnoreCase,
			input:   wtf8.String("\u0277\uA7DD"),
			want17:  false,
			want18:  true,
		},
		{
			name:    "RGI_Emoji sequence addition",
			pattern: `^\p{RGI_Emoji}$`,
			flags:   regexp.FlagUnicodeSets,
			input:   wtf8.String(string(rune(0x1F6D9))),
			want17:  false,
			want18:  true,
		},
	}

	var m regexp.Matcher
	for _, tc := range matchCases {
		for _, vc := range []struct {
			ver  unicodeversion.Version
			want bool
		}{
			{
				ver:  v17,
				want: tc.want17,
			},
			{
				ver:  v18,
				want: tc.want18,
			},
		} {
			re, err := regexp.CompileVersion(nil, vc.ver, tc.pattern, tc.flags)
			if err != nil {
				t.Errorf("%s (%s): CompileVersion failed: %v", tc.name, vc.ver, err)
				continue
			}
			caps, err := re.Match(nil, &m, tc.input, 0)
			if err != nil {
				t.Errorf("%s (%s): Match failed: %v", tc.name, vc.ver, err)
				continue
			}
			if got := caps != nil; got != vc.want {
				t.Errorf("%s (%s): matched = %v, want %v", tc.name, vc.ver, got, vc.want)
			}
		}
	}
}

func TestVersionScriptAndIdentifierValidation(t *testing.T) {
	v17 := unicodeversion.V17_0_0
	v18 := unicodeversion.V18_0_0

	// New script in Unicode 18.0.0 must be rejected in 17.0.0 and accepted in 18.0.0.
	if err := regexp.ValidateVersion(nil, v17, `\p{sc=Jurchen}`, "u"); err == nil {
		t.Errorf("ValidateVersion(17.0.0, Jurchen) = nil, want error")
	}
	if err := regexp.ValidateVersion(nil, v18, `\p{sc=Jurchen}`, "u"); err != nil {
		t.Errorf("ValidateVersion(18.0.0, Jurchen) = %v, want nil", err)
	}

	// ID_Start and ID_Continue differences directly and in named capture groups.
	if regexp.IsIDStartVersion(v17, 0x0558) {
		t.Errorf("IsIDStartVersion(17.0.0, U+0558) = true, want false")
	}
	if !regexp.IsIDStartVersion(v18, 0x0558) {
		t.Errorf("IsIDStartVersion(18.0.0, U+0558) = false, want true")
	}
	if regexp.IsIDContinueVersion(v17, 0x05C8) {
		t.Errorf("IsIDContinueVersion(17.0.0, U+05C8) = true, want false")
	}
	if !regexp.IsIDContinueVersion(v18, 0x05C8) {
		t.Errorf("IsIDContinueVersion(18.0.0, U+05C8) = false, want true")
	}

	idStartGroup := wtf8.String("(?<\u0558>a)")
	if err := regexp.ValidateVersion(nil, v17, idStartGroup, "u"); err == nil {
		t.Errorf("ValidateVersion(17.0.0, named group U+0558) = nil, want error")
	}
	if err := regexp.ValidateVersion(nil, v18, idStartGroup, "u"); err != nil {
		t.Errorf("ValidateVersion(18.0.0, named group U+0558) = %v, want nil", err)
	}

	idContGroup := wtf8.String("(?<a\u05C8>x)")
	if err := regexp.ValidateVersion(nil, v17, idContGroup, "u"); err == nil {
		t.Errorf("ValidateVersion(17.0.0, named group U+05C8) = nil, want error")
	}
	if err := regexp.ValidateVersion(nil, v18, idContGroup, "u"); err != nil {
		t.Errorf("ValidateVersion(18.0.0, named group U+05C8) = %v, want nil", err)
	}
}

func TestVersionPropertyHelpers(t *testing.T) {
	v17 := unicodeversion.V17_0_0
	v18 := unicodeversion.V18_0_0

	if !regexp.HasProperty(v18, "Soft_Dotted", 'i') || regexp.HasProperty(v18, "Soft_Dotted", 'a') {
		t.Errorf("HasProperty(Soft_Dotted) returned unexpected result")
	}
	if !regexp.HasProperty(v18, "Bidi_Control", '\u200E') || regexp.HasProperty(v18, "Bidi_Control", 'a') {
		t.Errorf("HasProperty(Bidi_Control) returned unexpected result")
	}
	if !regexp.HasProperty(v18, "White_Space", '\u00A0') || regexp.HasProperty(v18, "White_Space", 'a') {
		t.Errorf("HasProperty(White_Space) returned unexpected result")
	}
	if !regexp.HasScript(v18, "Greek", 'α') || regexp.HasScript(v18, "Greek", 'a') {
		t.Errorf("HasScript(Greek) returned unexpected result")
	}
	if !regexp.HasScript(v18, "Hebrew", 'א') || regexp.HasScript(v18, "Hebrew", 'a') {
		t.Errorf("HasScript(Hebrew) returned unexpected result")
	}
	if !regexp.HasCategory(v18, "Nd", '٠') || regexp.HasCategory(v18, "Nd", 'a') {
		t.Errorf("HasCategory(Nd) returned unexpected result")
	}
	if !regexp.HasCategory(v18, "L", 'α') || regexp.HasCategory(v18, "L", '0') {
		t.Errorf("HasCategory(L) returned unexpected result")
	}
	if !regexp.HasCategory(v18, "S", '$') || regexp.HasCategory(v18, "S", 'a') {
		t.Errorf("HasCategory(S) returned unexpected result")
	}
	if !regexp.HasCategory(v18, "Z", '\u00A0') || regexp.HasCategory(v18, "Z", 'a') {
		t.Errorf("HasCategory(Z) returned unexpected result")
	}
	if got := regexp.SimpleToUpper(v18, 'α'); got != 'Α' {
		t.Errorf("SimpleToUpper(18.0.0, 'α') = %U, want %U", got, 'Α')
	}
	if got := regexp.SimpleToUpper(v17, 0x0277); got != 0x0277 {
		t.Errorf("SimpleToUpper(17.0.0, U+0277) = %U, want U+0277", got)
	}
	if got := regexp.SimpleToUpper(v18, 0x0277); got != 0xA7DD {
		t.Errorf("SimpleToUpper(18.0.0, U+0277) = %U, want U+A7DD", got)
	}

	// Verify zero allocations on hot lookup paths after version tables are loaded.
	if allocs := testing.AllocsPerRun(100, func() {
		_ = regexp.IsIDStartVersion(v18, 'α')
		_ = regexp.IsIDContinueVersion(v18, 'α')
		_ = regexp.HasProperty(v18, "Soft_Dotted", 'i')
		_ = regexp.HasCategory(v18, "L", 'α')
		_ = regexp.HasScript(v18, "Greek", 'α')
		_ = regexp.SimpleToUpper(v18, 'α')
	}); allocs != 0 {
		t.Errorf("hot lookup path allocated %.1f times per run, want 0", allocs)
	}
}

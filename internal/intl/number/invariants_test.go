// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package number_test

import (
	"strings"
	"testing"
	"unicode"

	"github.com/hajimehoshi/ekuma/internal/intl/number"
	"github.com/hajimehoshi/ekuma/internal/intl/plural"
)

func isBidiControl(r rune) bool {
	switch r {
	case '\u061c', '\u200e', '\u200f', '\u202a', '\u202b', '\u202c', '\u202d', '\u202e',
		'\u2066', '\u2067', '\u2068', '\u2069':
		return true
	}
	return false
}

func TestNumberFormatPartsAndPluralInvariants(t *testing.T) {
	locales := []string{"en-US", "ar-EG", "de-DE", "fr-FR", "ja-JP", "pl-PL", "sr-RS"}
	notations := []string{"standard", "scientific", "engineering", "compact"}
	styles := []string{"decimal", "percent", "currency", "unit"}
	inputs := []string{"0", "-0", "1", "-1", "2", "12.345", "-1234.5", "1000", "1500000", "999999.9", "Infinity", "-Infinity", "NaN"}

	for _, l := range locales {
		for _, style := range styles {
			for _, notation := range notations {
				opts := &number.Options{
					Locale:                l,
					NumberingSystem:       "latn",
					Style:                 style,
					Currency:              "USD",
					CurrencyDisplay:       "symbol",
					CurrencySign:          "standard",
					Unit:                  "meter",
					UnitDisplay:           "short",
					Notation:              notation,
					CompactDisplay:        "short",
					UseGrouping:           "auto",
					SignDisplay:           "auto",
					MinimumIntegerDigits:  1,
					MinimumFractionDigits: 0,
					MaximumFractionDigits: 2,
					RoundingType:          number.FractionDigits,
					RoundingIncrement:     1,
					RoundingMode:          "halfExpand",
				}
				fm := number.NewFormatter(opts)
				for _, in := range inputs {
					x := number.Parse(in)
					parts := fm.Format(x, nil)
					if len(parts) == 0 {
						t.Fatalf("%s/%s/%s (%s): empty parts", l, style, notation, in)
					}
					if got, want := fm.FormatToString(x, nil), number.String(parts); got != want {
						t.Errorf("%s/%s/%s (%s): FormatToString=%q != join(Format)=%q", l, style, notation, in, got, want)
					}
					// Bidi controls must be emitted as literal parts, never inside percentSign.
					for _, p := range parts {
						if p.Type == "percentSign" {
							for _, r := range p.Value {
								if isBidiControl(r) {
									t.Errorf("%s/%s/%s (%s): bidi control %U inside percentSign %q", l, style, notation, in, r, p.Value)
								}
							}
						}
					}
				}
				// Range invariants on finite pairs.
				x, y := number.Parse("1"), number.Parse("1500")
				rparts := fm.FormatRange(x, y, nil)
				if len(rparts) == 0 {
					t.Errorf("%s/%s/%s: empty FormatRange", l, style, notation)
				}
				for _, p := range rparts {
					if p.Source != "shared" && p.Source != "startRange" && p.Source != "endRange" {
						t.Errorf("%s/%s/%s: invalid RangePart source %q", l, style, notation, p.Source)
					}
				}
			}
		}
	}
}

func TestNumberFormatForPluralMatchesNotationScaling(t *testing.T) {
	// Regression invariant for ca64185: FormatForPlural must scale scientific, engineering,
	// and compact values consistently with plural selection across notations.
	digits := number.Digits{
		MinimumIntegerDigits:  1,
		MinimumFractionDigits: 0,
		MaximumFractionDigits: 2,
		RoundingType:          number.FractionDigits,
		RoundingIncrement:     1,
		RoundingMode:          "halfExpand",
	}
	for _, tc := range []struct {
		locale      string
		notation    string
		compactLong bool
		in          string
		wantCat     string
	}{
		{"en", "compact", false, "1000", "other"}, // "1K" has exponent 3 -> plural uses 1e3 (1000 -> other)
		{"fr", "compact", true, "1000000", "many"},
		{"en", "scientific", false, "1000", "other"},
		{"en", "engineering", false, "1000", "other"},
		{"en", "standard", false, "1", "one"},
	} {
		s, e := number.FormatForPlural(tc.locale, tc.notation, tc.compactLong, digits, number.Parse(tc.in))
		if s == "" {
			t.Errorf("%+v: empty formatted string", tc)
			continue
		}
		for _, r := range s {
			if !unicode.IsDigit(r) && r != '.' {
				t.Errorf("%+v: unexpected rune %q in FormatForPlural string %q", tc, r, s)
			}
		}
		if got := plural.Select(tc.locale, false, s, e); got != tc.wantCat {
			t.Errorf("%+v: FormatForPlural=(%q, %d) -> plural %q, want %q", tc, s, e, got, tc.wantCat)
		}
	}
}

func FuzzNumberFormat(f *testing.F) {
	f.Add("1234.567", uint8(0), uint8(0), uint8(0))
	f.Add("-0", uint8(1), uint8(1), uint8(2))
	f.Add("1e21", uint8(2), uint8(2), uint8(3))
	f.Add("999999.999", uint8(3), uint8(3), uint8(1))
	f.Add("NaN", uint8(0), uint8(0), uint8(0))
	f.Add("-Infinity", uint8(1), uint8(2), uint8(1))

	locales := []string{"en-US", "ar-EG", "de-DE", "fr-FR", "ja-JP", "pl-PL", "sr-RS"}
	styles := []string{"decimal", "percent", "currency", "unit"}
	notations := []string{"standard", "scientific", "engineering", "compact"}

	f.Fuzz(func(t *testing.T, raw string, locIdx, styleIdx, notIdx uint8) {
		if len(raw) > 64 {
			return
		}
		x := number.Parse(raw)
		opts := &number.Options{
			Locale:                locales[int(locIdx)%len(locales)],
			NumberingSystem:       "latn",
			Style:                 styles[int(styleIdx)%len(styles)],
			Currency:              "USD",
			CurrencyDisplay:       "symbol",
			CurrencySign:          "standard",
			Unit:                  "meter",
			UnitDisplay:           "short",
			Notation:              notations[int(notIdx)%len(notations)],
			CompactDisplay:        "short",
			UseGrouping:           "auto",
			SignDisplay:           "auto",
			MinimumIntegerDigits:  1,
			MinimumFractionDigits: 0,
			MaximumFractionDigits: 3,
			RoundingType:          number.FractionDigits,
			RoundingIncrement:     1,
			RoundingMode:          "halfExpand",
		}
		fm := number.NewFormatter(opts)
		parts := fm.Format(x, nil)
		joined := number.String(parts)
		if got := fm.FormatToString(x, nil); got != joined {
			t.Fatalf("FormatToString(%q) = %q != join(Format) = %q", raw, got, joined)
		}
		if !x.IsNaN() {
			rparts := fm.FormatRange(x, x, nil)
			var b strings.Builder
			for _, p := range rparts {
				b.WriteString(p.Value)
			}
			if b.Len() == 0 {
				t.Fatalf("FormatRange(%q, %q) produced empty output", raw, raw)
			}
		}
	})
}

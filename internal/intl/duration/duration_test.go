// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package duration_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/duration"
)

func TestDurationFormatInvariants(t *testing.T) {
	locales := []string{"en-US", "de-DE", "fr-FR", "ja-JP", "ar-EG", "sv-SE", "zh-CN"}
	styles := []string{"long", "short", "narrow", "digital"}
	sample := duration.Duration{0, 0, 0, 1, 2, 3, 4, 500, 0, 0}
	zero := duration.Duration{}
	neg := duration.Duration{0, 0, 0, 0, -1, -5, -9, 0, 0, 0}

	for _, l := range locales {
		df := duration.DigitalFormatOf(l)
		if df.HourMinuteSeparator == "" || df.MinuteSecondSeparator == "" {
			t.Errorf("%s: empty digital separator in %+v", l, df)
		}
		for _, style := range styles {
			opts := duration.Options{
				Locale:           l,
				NumberingSystem:  "latn",
				Style:            style,
				FractionalDigits: -1,
				DigitalFormat:    df,
			}
			for i := range opts.Units {
				if style == "digital" {
					switch i {
					case duration.Hours:
						if df.TwoDigitHours {
							opts.Units[i] = duration.UnitOptions{Style: "2-digit", Display: "always"}
						} else {
							opts.Units[i] = duration.UnitOptions{Style: "numeric", Display: "always"}
						}
					case duration.Minutes, duration.Seconds:
						opts.Units[i] = duration.UnitOptions{Style: "2-digit", Display: "always"}
					case duration.Milliseconds, duration.Microseconds, duration.Nanoseconds:
						opts.Units[i] = duration.UnitOptions{Style: "fractional", Display: "auto"}
					default:
						opts.Units[i] = duration.UnitOptions{Style: "short", Display: "auto"}
					}
				} else {
					opts.Units[i] = duration.UnitOptions{Style: style, Display: "auto"}
				}
			}
			for _, d := range []duration.Duration{sample, zero, neg} {
				if !d.IsValid() {
					t.Fatalf("expected valid duration %+v", d)
				}
				parts := opts.Format(&d)
				if d == zero && style != "digital" {
					if len(parts) != 0 {
						t.Errorf("%s/%s (zero): expected empty Format parts when all displays are auto, got %+v", l, style, parts)
					}
					continue
				}
				if len(parts) == 0 {
					t.Errorf("%s/%s (%+v): empty Format parts", l, style, d)
					continue
				}
				var b strings.Builder
				for _, p := range parts {
					if p.Type == "" {
						t.Errorf("%s/%s: empty part type in %+v", l, style, p)
					}
					b.WriteString(p.Value)
				}
				if b.Len() == 0 {
					t.Errorf("%s/%s (%+v): formatted to empty string", l, style, d)
				}
			}
		}
	}
}

func TestDurationIsValidRejectsMixedSigns(t *testing.T) {
	mixed := duration.Duration{0, 0, 0, 1, -1, 0, 0, 0, 0, 0}
	if mixed.IsValid() {
		t.Errorf("IsValid accepted mixed-sign duration %+v", mixed)
	}
}

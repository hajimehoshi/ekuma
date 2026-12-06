// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package reltime_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/intl/reltime"
)

func TestReltimePatternsInvariants(t *testing.T) {
	locales := []locale.CLDR{"en-US", "ja-JP", "sr-Cyrl-RS", "ar-EG", "de-DE", "fr-FR"}
	units := []string{"year", "quarter", "month", "week", "day", "hour", "minute", "second"}
	styles := []string{"long", "short", "narrow"}
	cats := []string{"zero", "one", "two", "few", "many", "other"}

	for _, l := range locales {
		for _, u := range units {
			for _, s := range styles {
				ps := reltime.PatternsOf(l, u, s)
				for _, past := range []bool{false, true} {
					for _, cat := range cats {
						p := ps.Pattern(past, cat)
						if p == "" {
							t.Errorf("%s/%s/%s past=%v cat=%s: empty pattern", l, u, s, past, cat)
						}
						if cat == "other" && !strings.Contains(p, "{0}") {
							t.Errorf("%s/%s/%s past=%v cat=%s: pattern %q missing {0}", l, u, s, past, cat, p)
						}
					}
				}
			}
		}
	}
	if got, ok := reltime.PatternsOf("en-US", "day", "long").Named("-1"); !ok || got != "yesterday" {
		t.Errorf("en-US day -1: got (%q, %v), want (\"yesterday\", true)", got, ok)
	}
}

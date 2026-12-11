// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package displaynames_test

import (
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/displaynames"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
)

func TestDisplayNamesBasicAndFallbacks(t *testing.T) {
	for _, short := range []bool{false, true} {
		n := displaynames.New("en", short)
		if v, ok := n.Region("US"); !ok || v == "" {
			t.Errorf("Region(US, short=%v) = (%q, %v)", short, v, ok)
		}
		if v, ok := n.Script("Latn"); !ok || v == "" {
			t.Errorf("Script(Latn, short=%v) = (%q, %v)", short, v, ok)
		}
		if v, ok := n.Calendar("gregory"); !ok || v == "" {
			t.Errorf("Calendar(gregory, short=%v) = (%q, %v)", short, v, ok)
		}
		if v, ok := n.Currency("USD"); !ok || v == "" {
			t.Errorf("Currency(USD, short=%v) = (%q, %v)", short, v, ok)
		}
		for _, field := range []string{"era", "year", "quarter", "month", "weekOfYear", "weekday", "day", "dayPeriod", "hour", "minute", "second", "timeZoneName"} {
			if !displaynames.IsDateTimeField(field) {
				t.Errorf("IsDateTimeField(%q) = false", field)
			}
			for _, style := range []string{"long", "short", "narrow"} {
				if v, ok := n.DateTimeField(field, style); !ok || v == "" {
					t.Errorf("DateTimeField(%q, %q) = (%q, %v)", field, style, v, ok)
				}
			}
		}
	}
}

func TestDisplayNamesUntranslatedRegularVariantUsesCode(t *testing.T) {
	// Regression invariant for cd23f86: untranslated regular variants qualify the language
	// name using their canonical subtag instead of failing.
	n := displaynames.New("en", false)
	tag, ok := locale.ParsePolled("sl-rozaj", nil)
	if !ok {
		t.Fatal("Parse(sl-rozaj) failed")
	}
	v, ok := n.Language(tag.CanonicalizePolled(nil).LanguageID, true)
	if !ok || v == "" {
		t.Fatalf("Language(sl-rozaj) = (%q, %v), want non-empty", v, ok)
	}
	// Unknown non-regular variant must report false.
	badTag, ok := locale.ParsePolled("en-zzzzzzzz", nil)
	if !ok {
		t.Fatal("Parse(en-zzzzzzzz) failed")
	}
	if v, ok := n.Language(badTag.CanonicalizePolled(nil).LanguageID, false); ok {
		t.Errorf("Language(en-zzzzzzzz) unexpectedly succeeded with %q", v)
	}
	// Nested parentheses in localized language names should be bracket-escaped.
	if strings.Contains(v, "((") {
		t.Errorf("unexpected unescaped nested parentheses in %q", v)
	}
}

func BenchmarkDisplayNamesLanguage(b *testing.B) {
	n := displaynames.New("en", false)
	for _, code := range []string{"en-US", "en-Latn-US", "sl-Latn-SI-rozaj"} {
		tag, ok := locale.ParsePolled(code, nil)
		if !ok {
			b.Fatalf("Parse(%q) failed", code)
		}
		id := tag.CanonicalizePolled(nil).LanguageID
		b.Run(code, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, ok := n.Language(id, false); !ok {
					b.Fatalf("Language(%q) failed", code)
				}
			}
		})
	}
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package locale_test

import (
	"slices"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/locale"
)

func TestCollations(t *testing.T) {
	clear(locale.Collations())
	want := []string{
		"compat", "dict", "emoji", "eor", "phonebk", "phonetic",
		"pinyin", "searchjl", "stroke", "trad", "unihan", "zhuyin",
	}
	if got := locale.Collations(); !slices.Equal(got, want) {
		t.Errorf("Collations() after clearing a previous result = %q, want %q", got, want)
	}
}

func TestTimeZones(t *testing.T) {
	first := locale.TimeZones()
	if len(first) == 0 {
		t.Fatal("TimeZones() returned empty slice")
	}
	if !slices.IsSorted(first) {
		t.Errorf("TimeZones() is not sorted")
	}
	if !slices.Contains(first, "UTC") {
		t.Errorf("TimeZones() missing UTC")
	}
	want := slices.Clone(first)
	clear(first)
	if got := locale.TimeZones(); !slices.Equal(got, want) {
		t.Errorf("TimeZones() after clearing a previous result did not match original")
	}
}

func TestNumberingSystemOf(t *testing.T) {
	for _, tc := range []struct {
		locale  string
		want    string
		wantAll []string
	}{
		{
			// as-IN has no numbers of its own and inherits those of as.
			locale: "as-IN",
			want:   "beng",
		},
		{
			// bn-IN has its own default numbering system, unlike its parent bn, while keeping native beng.
			locale:  "bn-IN",
			want:    "latn",
			wantAll: []string{"latn", "beng"},
		},
		{
			// ar uses latn by default and arab as its native numbering system.
			locale:  "ar",
			want:    "latn",
			wantAll: []string{"latn", "arab"},
		},
		{
			// ar-SA overrides default latn with arab, matching its native numbering system.
			locale: "ar-SA",
			want:   "arab",
		},
		{
			// Scriptless available locales map through DataLocale to their CLDR data locale.
			locale: "pa-PK",
			want:   "arabext",
		},
		{
			locale: "ks-IN",
			want:   "arabext",
		},
		{
			locale:  "mni-IN",
			want:    "beng",
			wantAll: []string{"beng", "latn"},
		},
		{
			locale:  "sat-IN",
			want:    "olck",
			wantAll: []string{"olck", "latn"},
		},
		{
			locale: "sd-PK",
			want:   "arab",
		},
		{
			locale: "uz-AF",
			want:   "arabext",
		},
	} {
		if got := locale.NumberingSystemOf(locale.DataLocale(tc.locale)); got != tc.want {
			t.Errorf("NumberingSystemOf(DataLocale(%q)): got %q, want %q", tc.locale, got, tc.want)
		}
		tag, ok := locale.Parse(nil, tc.locale)
		if !ok {
			t.Fatalf("Parse(%q) failed", tc.locale)
		}
		wantAll := tc.wantAll
		if wantAll == nil {
			wantAll = []string{tc.want}
		}
		if got := locale.NumberingSystemsOf(nil, tag.Canonicalize(nil)); !slices.Equal(got, wantAll) {
			t.Errorf("NumberingSystemsOf(%q): got %q, want %q", tc.locale, got, wantAll)
		}
	}
}

func BenchmarkTimeZones(b *testing.B) {
	// Warm up any one-time initialization.
	_ = locale.TimeZones()
	b.ReportAllocs()
	for b.Loop() {
		_ = locale.TimeZones()
	}
}

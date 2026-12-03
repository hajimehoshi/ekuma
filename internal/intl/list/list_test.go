// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package list_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/list"
)

func TestListFormatElementPreservation(t *testing.T) {
	locales := []string{"en-US", "es-ES", "he-IL", "ja-JP", "ar-EG", "ur-PK", "de-DE"}
	types := []string{"conjunction", "disjunction", "unit"}
	styles := []string{"long", "short", "narrow"}
	inputs := [][]string{
		{},
		{""},
		{"a"},
		{"a", "b"},
		{"a", "i", "hi", "hia", "o", "ho", "8", "11", "שלום", "abc"},
	}

	for _, l := range locales {
		for _, typ := range types {
			for _, style := range styles {
				fm := list.NewFormatter(l, typ, style)
				for _, in := range inputs {
					parts := fm.Format(in)
					var elems []string
					for _, p := range parts {
						if p.Type != "element" && p.Type != "literal" {
							t.Errorf("%s/%s/%s: unexpected part type %q", l, typ, style, p.Type)
						}
						if p.Type == "element" {
							elems = append(elems, p.Value)
						}
					}
					if !slices.Equal(elems, in) {
						t.Errorf("%s/%s/%s (%q): elements=%q, want %q", l, typ, style, in, elems, in)
					}
				}
			}
		}
	}
}

func BenchmarkListFormat(b *testing.B) {
	b.Run("English", func(b *testing.B) {
		fm := list.NewFormatter("en-US", "conjunction", "long")
		in := []string{"apples", "bananas", "cherries", "dates", "elderberries"}
		b.ReportAllocs()
		for b.Loop() {
			_ = fm.Format(in)
		}
	})
	b.Run("SpanishLongElement", func(b *testing.B) {
		fm := list.NewFormatter("es-ES", "conjunction", "long")
		longItem := "I" + strings.Repeat("abcdefghij", 100)
		in := []string{"uno", "dos", longItem}
		b.ReportAllocs()
		for b.Loop() {
			_ = fm.Format(in)
		}
	})
	b.Run("LargeList", func(b *testing.B) {
		fm := list.NewFormatter("en-US", "conjunction", "long")
		in := make([]string, 100)
		for i := range in {
			in[i] = "item"
		}
		b.ReportAllocs()
		for b.Loop() {
			_ = fm.Format(in)
		}
	})
}

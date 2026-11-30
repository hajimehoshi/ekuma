// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package list_test

import (
	"slices"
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

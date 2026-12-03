// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package list

import (
	"slices"
	"testing"
)

func TestChangesToEAndU(t *testing.T) {
	eCases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"i", true},
		{"I", true},
		{"Iglesia", true},
		{"hi", true},
		{"HI", true},
		{"hijo", true},
		{"HIJO", true},
		{"hia", false},
		{"HIA", false},
		{"hie", false},
		{"HiElo", false},
		{"hola", false},
		{"a", false},
	}
	for _, tc := range eCases {
		if got := changesToE(tc.in); got != tc.want {
			t.Errorf("changesToE(%q) = %t, want %t", tc.in, got, tc.want)
		}
	}
	uCases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"o", true},
		{"O", true},
		{"Oso", true},
		{"ho", true},
		{"HO", true},
		{"Hora", true},
		{"8", true},
		{"80", true},
		{"11", true},
		{"11 cosas", true},
		{"110", false},
		{"1", false},
		{"hola", true},
		{"hijo", false},
	}
	for _, tc := range uCases {
		if got := changesToU(tc.in); got != tc.want {
			t.Errorf("changesToU(%q) = %t, want %t", tc.in, got, tc.want)
		}
	}
}

func TestFormatNestedEquivalence(t *testing.T) {
	refNested := func(f *Formatter, list []string) []Part {
		pattern := func(i int) string {
			switch {
			case i == 0:
				return f.start
			case i < len(list)-2:
				return f.middle
			}
			return f.end
		}
		parts := []Part{{Type: "element", Value: list[len(list)-1]}}
		for i := len(list) - 2; i >= 0; i-- {
			parts = deconstruct(pattern(i), []Part{{Type: "element", Value: list[i]}}, parts)
		}
		return parts
	}
	cases := []struct {
		name               string
		start, middle, end string
	}{
		{"reversed", "{1}, {0}", "{1}; {0}", "{1} & {0}"},
		{"wrapped", "({0}:{1})", "[{0}|{1}]", "<{0}/{1}>"},
		{"dup0", "{0}+{0},{1}", "{0},{1}", "{0}&{1}"},
		{"no1_in_middle", "({1})", "{0}!", "{0}-{1}"},
		{"multi1", "{1}/{0}/{1}", "{0},{1}", "{0}&{1}"},
	}
	in := []string{"a", "b", "c", "d", "e"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &Formatter{
				start:       tc.start,
				middle:      tc.middle,
				end:         tc.end,
				startSplit:  makeSplitPattern(tc.start),
				middleSplit: makeSplitPattern(tc.middle),
				endSplit:    makeSplitPattern(tc.end),
			}
			got := f.Format(in)
			want := refNested(f, in)
			if !slices.Equal(got, want) {
				t.Errorf("got  %v\nwant %v", got, want)
			}
		})
	}
}

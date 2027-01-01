// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package displaynames

import (
	"strings"
	"testing"
)

func TestReplacePairMatchesNewReplacer(t *testing.T) {
	cases := []struct {
		pattern, a0, a1 string
	}{
		{"{0} ({1})", "English", "United States"},
		{"{0}, {1}", "Latin", "United States"},
		{"{1} ({0})", "English", "United States"},
		{"{0}{1}", "A", "B"},
		{"{0}", "only", "unused"},
		{"{1}", "unused", "only"},
		{"no placeholders", "a", "b"},
		{"", "a", "b"},
		{"{0} ({1})", "{1}", "{0}"},
		{"{{0}} {{1}} {2} {0", "X", "Y"},
		{"{0} {0} {1} {1}", "a", "b"},
		{"{0}", "", "b"},
	}
	for _, tc := range cases {
		got := replacePair(nil, tc.pattern, tc.a0, tc.a1)
		want := strings.NewReplacer("{0}", tc.a0, "{1}", tc.a1).Replace(tc.pattern)
		if got != want {
			t.Errorf("replacePair(%q, %q, %q) = %q, want %q", tc.pattern, tc.a0, tc.a1, got, want)
		}
	}
}

func TestJoinQualifiersMatchesRepeatedReplacePair(t *testing.T) {
	seps := []string{
		"{0}, {1}",
		"[{0} | {1}]",
		"{1}, {0}",
		"<{1} / {0}>",
		"{0} + {0} + {1}",
		"fixed",
	}
	inputs := [][]string{
		{"A"},
		{"A", "B"},
		{"A", "B", "C", "D"},
		{"{1}", "{0}", "C"},
	}
	for _, sep := range seps {
		for _, qs := range inputs {
			got := joinQualifiers(nil, sep, qs)
			want := qs[0]
			for _, q := range qs[1:] {
				want = replacePair(nil, sep, want, q)
			}
			if got != want {
				t.Errorf("joinQualifiers(%q, %q) = %q, want %q", sep, qs, got, want)
			}
		}
	}
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp

import (
	"slices"
	"testing"
)

// TestBuiltInClassSetsFoldClosed verifies that the built-in class escape sets used without
// calling foldClosure are exact fixed points of foldClosure in their respective modes.
func TestBuiltInClassSetsFoldClosed(t *testing.T) {
	cases := []struct {
		name        string
		set         charSet
		unicodeMode bool
	}{
		{"digitSet/ucs2", digitSet, false},
		{"digitSet/unicode", digitSet, true},
		{"spaceSet/ucs2", spaceSet, false},
		{"spaceSet/unicode", spaceSet, true},
		{"wordSet/ucs2", wordSet, false},
		{"wordSetUnicodeFold/unicode", wordSetUnicodeFold, true},
	}
	for _, tc := range cases {
		if got := foldClosure(tc.set, tc.unicodeMode); !slices.Equal(got, tc.set) {
			t.Errorf("%s: foldClosure changed set: got %v, want %v", tc.name, got, tc.set)
		}
	}
}

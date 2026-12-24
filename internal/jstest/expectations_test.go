// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package jstest_test

import (
	"slices"
	"testing"

	"github.com/hajimehoshi/ekuma"
	"github.com/hajimehoshi/ekuma/internal/jstest"
)

func TestParseExpectationsOutcomesAndSkip(t *testing.T) {
	const input = `[
		{
			"outcome": "fail",
			"reason": "explicit fail",
			"paths": ["test/explicit-fail.js"]
		},
		{
			"skip": true,
			"reason": "short skip label",
			"comment": "detailed rationale for skipping",
			"paths": ["test/skip.js"]
		},
		{
			"outcome": "pass/fail",
			"reason": "either outcome allowed",
			"paths": ["test/pass-fail.js"]
		}
	]`
	list, err := jstest.ParseExpectations([]byte(input), 64, ekuma.UnicodeVersion{
		Major: 17,
	})
	if err != nil {
		t.Fatalf("ParseExpectations: %v", err)
	}
	for _, tc := range []struct {
		file       string
		wantMode   jstest.ExpectationMode
		wantReason string
	}{
		{
			file:       "test/explicit-fail.js",
			wantMode:   jstest.ExpectFail,
			wantReason: "explicit fail",
		},
		{
			file:       "test/skip.js",
			wantMode:   jstest.ExpectSkip,
			wantReason: "short skip label",
		},
		{
			file:       "test/pass-fail.js",
			wantMode:   jstest.ExpectPassOrFail,
			wantReason: "either outcome allowed",
		},
	} {
		mode, reason, ok := list.Match(tc.file)
		if !ok {
			t.Errorf("Match(%q): got no match, want %v", tc.file, tc.wantMode)
			continue
		}
		if mode != tc.wantMode || reason != tc.wantReason {
			t.Errorf("Match(%q) = (%v, %q), want (%v, %q)", tc.file, mode, reason, tc.wantMode, tc.wantReason)
		}
	}
	if unseen := list.Unseen(); len(unseen) != 0 {
		t.Errorf("Unseen() = %v, want empty", unseen)
	}
}

func TestParseExpectationsValidationErrors(t *testing.T) {
	v17 := ekuma.UnicodeVersion{
		Major: 17,
	}
	for _, tc := range []struct {
		name  string
		input string
	}{
		{
			name:  "null top level",
			input: `null`,
		},
		{
			name:  "unknown member typo",
			input: `[{"outcome": "fail", "reason": "r", "patsh": ["a.js"], "paths": ["a.js"]}]`,
		},
		{
			name:  "unknown condition member",
			input: `[{"outcome": "fail", "when": {"os": "linux"}, "reason": "r", "paths": ["a.js"]}]`,
		},
		{
			name:  "missing outcome when skip is false",
			input: `[{"reason": "r", "paths": ["a.js"]}]`,
		},
		{
			name:  "unknown outcome",
			input: `[{"outcome": "skip", "reason": "r", "paths": ["a.js"]}]`,
		},
		{
			name:  "skip combined with outcome",
			input: `[{"skip": true, "outcome": "pass/fail", "reason": "r", "paths": ["a.js"]}]`,
		},
		{
			name:  "empty reason",
			input: `[{"outcome": "fail", "reason": "   ", "paths": ["a.js"]}]`,
		},
		{
			name:  "empty paths",
			input: `[{"outcome": "fail", "reason": "r", "paths": []}]`,
		},
		{
			name:  "whitespace-padded path",
			input: `[{"outcome": "fail", "reason": "r", "paths": [" a.js"]}]`,
		},
		{
			name:  "empty path",
			input: `[{"outcome": "fail", "reason": "r", "paths": [""]}]`,
		},
		{
			name:  "duplicate path within group",
			input: `[{"outcome": "fail", "when": {"arch": "32-bit"}, "reason": "r", "paths": ["a.js", "a.js"]}]`,
		},
		{
			name:  "empty when object",
			input: `[{"outcome": "fail", "when": {}, "reason": "r", "paths": ["a.js"]}]`,
		},
		{
			name:  "unknown arch",
			input: `[{"outcome": "fail", "when": {"arch": "128-bit"}, "reason": "r", "paths": ["a.js"]}]`,
		},
		{
			name:  "unicode operator without version",
			input: `[{"outcome": "fail", "when": {"unicode": ">="}, "reason": "r", "paths": ["a.js"]}]`,
		},
		{
			name:  "unicode invalid operator",
			input: `[{"outcome": "fail", "when": {"unicode": "==17.0.0"}, "reason": "r", "paths": ["a.js"]}]`,
		},
		{
			name:  "unicode malformed version",
			input: `[{"outcome": "fail", "when": {"unicode": ">=18.0"}, "reason": "r", "paths": ["a.js"]}]`,
		},
		{
			name:  "unicode whitespace",
			input: `[{"outcome": "fail", "when": {"unicode": ">= 18.0.0"}, "reason": "r", "paths": ["a.js"]}]`,
		},
		{
			name: "duplicate active path across groups",
			input: `[
				{"outcome": "fail", "reason": "first", "paths": ["a.js"]},
				{"outcome": "fail", "when": {"unicode": "17.0.0"}, "reason": "second", "paths": ["a.js"]}
			]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := jstest.ParseExpectations([]byte(tc.input), 64, v17); err == nil {
				t.Errorf("ParseExpectations(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestParseExpectationsConditions(t *testing.T) {
	const input = `[
		{"outcome": "fail", "when": {"arch": "64-bit"}, "reason": "64", "paths": ["arch64.js"]},
		{"outcome": "fail", "when": {"arch": "32-bit"}, "reason": "32", "paths": ["arch32.js"]},
		{"outcome": "fail", "when": {"unicode": "17.0.0"}, "reason": "bare17", "paths": ["bare17.js"]},
		{"outcome": "fail", "when": {"unicode": "=18.0.0"}, "reason": "eq18", "paths": ["eq18.js"]},
		{"outcome": "fail", "when": {"unicode": "!=17.0.0"}, "reason": "ne17", "paths": ["ne17.js"]},
		{"outcome": "fail", "when": {"unicode": "<18.0.0"}, "reason": "lt18", "paths": ["lt18.js"]},
		{"outcome": "fail", "when": {"unicode": "<=17.0.0"}, "reason": "le17", "paths": ["le17.js"]},
		{"outcome": "fail", "when": {"unicode": ">17.0.0"}, "reason": "gt17", "paths": ["gt17.js"]},
		{"outcome": "fail", "when": {"unicode": ">=18.0.0"}, "reason": "ge18", "paths": ["ge18.js"]},
		{"outcome": "fail", "when": {"arch": "64-bit", "unicode": ">=18.0.0"}, "reason": "and", "paths": ["and.js"]}
	]`
	v17 := ekuma.UnicodeVersion{
		Major: 17,
	}
	v18 := ekuma.UnicodeVersion{
		Major: 18,
	}
	for _, tc := range []struct {
		name     string
		archBits int
		ver      ekuma.UnicodeVersion
		want     map[string]bool
	}{
		{
			name:     "64-bit Unicode 17",
			archBits: 64,
			ver:      v17,
			want: map[string]bool{
				"arch64.js": true,
				"arch32.js": false,
				"bare17.js": true,
				"eq18.js":   false,
				"ne17.js":   false,
				"lt18.js":   true,
				"le17.js":   true,
				"gt17.js":   false,
				"ge18.js":   false,
				"and.js":    false,
			},
		},
		{
			name:     "32-bit Unicode 18",
			archBits: 32,
			ver:      v18,
			want: map[string]bool{
				"arch64.js": false,
				"arch32.js": true,
				"bare17.js": false,
				"eq18.js":   true,
				"ne17.js":   true,
				"lt18.js":   false,
				"le17.js":   false,
				"gt17.js":   true,
				"ge18.js":   true,
				"and.js":    false,
			},
		},
		{
			name:     "64-bit Unicode 18",
			archBits: 64,
			ver:      v18,
			want: map[string]bool{
				"arch64.js": true,
				"arch32.js": false,
				"bare17.js": false,
				"eq18.js":   true,
				"ne17.js":   true,
				"lt18.js":   false,
				"le17.js":   false,
				"gt17.js":   true,
				"ge18.js":   true,
				"and.js":    true,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			list, err := jstest.ParseExpectations([]byte(input), tc.archBits, tc.ver)
			if err != nil {
				t.Fatalf("ParseExpectations: %v", err)
			}
			for file, wantActive := range tc.want {
				_, _, got := list.Match(file)
				if got != wantActive {
					t.Errorf("Match(%q) = %v, want %v", file, got, wantActive)
				}
			}
			// Inactive entries visited by Match must still be marked seen.
			if unseen := list.Unseen(); len(unseen) != 0 {
				t.Errorf("Unseen() = %v, want empty", unseen)
			}
		})
	}
}

func TestParseExpectationsORSemanticsAndDirectoryOverrides(t *testing.T) {
	const input = `[
		{
			"skip": true,
			"reason": "dir skip",
			"paths": ["test/dir/"]
		},
		{
			"outcome": "fail",
			"when": {"unicode": "17.0.0"},
			"reason": "v17 override",
			"paths": ["test/dir/case.js", "test/shared.js"]
		},
		{
			"outcome": "pass/fail",
			"when": {"unicode": "18.0.0"},
			"reason": "v18 override",
			"paths": ["test/shared.js"]
		},
		{
			"outcome": "fail",
			"when": {"arch": "32-bit"},
			"reason": "inactive only",
			"paths": ["test/inactive.js", "test/missing.js"]
		}
	]`
	v17 := ekuma.UnicodeVersion{
		Major: 17,
	}
	v18 := ekuma.UnicodeVersion{
		Major: 18,
	}

	// Under Unicode 17 (64-bit): test/dir/case.js uses the active file override,
	// test/shared.js uses the v17 group, and test/inactive.js is inactive.
	list17, err := jstest.ParseExpectations([]byte(input), 64, v17)
	if err != nil {
		t.Fatalf("ParseExpectations(17): %v", err)
	}
	if outcome, reason, ok := list17.Match("test/dir/case.js"); !ok || outcome != jstest.ExpectFail || reason != "v17 override" {
		t.Errorf("v17 test/dir/case.js = (%v, %q, %v), want (ExpectFail, %q, true)", outcome, reason, ok, "v17 override")
	}
	if outcome, reason, ok := list17.Match("test/shared.js"); !ok || outcome != jstest.ExpectFail || reason != "v17 override" {
		t.Errorf("v17 test/shared.js = (%v, %q, %v), want (ExpectFail, %q, true)", outcome, reason, ok, "v17 override")
	}
	if _, _, ok := list17.Match("test/inactive.js"); ok {
		t.Error("v17 test/inactive.js matched, want inactive")
	}
	if got, want := list17.Unseen(), []string{"test/missing.js"}; !slices.Equal(got, want) {
		t.Errorf("v17 Unseen() = %v, want %v", got, want)
	}

	// Under Unicode 18 (64-bit): test/dir/case.js is inactive so the active parent
	// directory skip applies, and test/shared.js uses the v18 group.
	list18, err := jstest.ParseExpectations([]byte(input), 64, v18)
	if err != nil {
		t.Fatalf("ParseExpectations(18): %v", err)
	}
	if outcome, reason, ok := list18.Match("test/dir/case.js"); !ok || outcome != jstest.ExpectSkip || reason != "dir skip" {
		t.Errorf("v18 test/dir/case.js = (%v, %q, %v), want (ExpectSkip, %q, true)", outcome, reason, ok, "dir skip")
	}
	if outcome, reason, ok := list18.Match("test/shared.js"); !ok || outcome != jstest.ExpectPassOrFail || reason != "v18 override" {
		t.Errorf("v18 test/shared.js = (%v, %q, %v), want (ExpectPassOrFail, %q, true)", outcome, reason, ok, "v18 override")
	}
	if _, _, ok := list18.Match("test/inactive.js"); ok {
		t.Error("v18 test/inactive.js matched, want inactive")
	}
	if got, want := list18.Unseen(), []string{"test/missing.js"}; !slices.Equal(got, want) {
		t.Errorf("v18 Unseen() = %v, want %v", got, want)
	}
}

func TestCheckedInExpectationFiles(t *testing.T) {
	versions := []ekuma.UnicodeVersion{
		{
			Major: 17,
		},
		{
			Major: 18,
		},
	}
	for _, file := range []string{
		"testdata/v8-expectations.json",
		"testdata/test262-expectations.json",
	} {
		for _, ver := range versions {
			if _, err := jstest.ReadExpectations(file, ver); err != nil {
				t.Errorf("ReadExpectations(%q, %s): %v", file, ver, err)
			}
		}
	}
}

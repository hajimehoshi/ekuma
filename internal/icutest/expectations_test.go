// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package icutest_test

import (
	"maps"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/icutest"
)

func TestParseExpectations(t *testing.T) {
	const input = `[
		{
			"reason": "shared group result across versioned fixtures",
			"result": "-23,-24",
			"cases": [
				{"fixture": "icu-78/rbbitst.txt", "lines": [1584]},
				{"fixture": "icu-79/rbbitst.txt", "lines": [1584]}
			]
		},
		{
			"reason": "per-case result values",
			"comment": "reference note",
			"cases": [
				{"fixture": "format.txt", "lines": [35], "result": "8/8/07, 6:54 PM"},
				{"fixture": "dtifmtts.cpp/formatRange", "lines": [430, 431], "result": "Oct – Oct"}
			]
		},
		{
			"reason": "nested operation prefix",
			"result": "web-spaces",
			"cases": [
				{"fixture": "dtifmtts.cpp/formatRange/hh", "lines": [2135, 2137]}
			]
		},
		{
			"reason": "locale operations",
			"cases": [
				{"operation": "maximize", "input": "und", "result": "en-Latn-US"},
				{"operation": "minimize", "input": "en-Latn-US", "result": "en"},
				{"operation": "Intl.getCanonicalLocales", "input": "sh", "result": "sr-Latn"}
			]
		}
	]`

	locales, fixtures, err := icutest.ParseExpectations([]byte(input))
	if err != nil {
		t.Fatalf("ParseExpectations: %v", err)
	}

	if got, want := fixtures["icu-78/rbbitst.txt"][1584], "-23,-24"; got != want {
		t.Errorf("fixtures[icu-78/rbbitst.txt][1584] = %q, want %q", got, want)
	}
	if got, want := fixtures["icu-79/rbbitst.txt"][1584], "-23,-24"; got != want {
		t.Errorf("fixtures[icu-79/rbbitst.txt][1584] = %q, want %q", got, want)
	}
	if got, want := fixtures["format.txt"][35], "8/8/07, 6:54 PM"; got != want {
		t.Errorf("fixtures[format.txt][35] = %q, want %q", got, want)
	}
	if got, want := fixtures["dtifmtts.cpp/formatRange"][431], "Oct – Oct"; got != want {
		t.Errorf("fixtures[dtifmtts.cpp/formatRange][431] = %q, want %q", got, want)
	}
	if got, want := fixtures["dtifmtts.cpp/formatRange/hh"][2137], "web-spaces"; got != want {
		t.Errorf("fixtures[dtifmtts.cpp/formatRange/hh][2137] = %q, want %q", got, want)
	}
	if got, want := locales["maximize"]["und"], "en-Latn-US"; got != want {
		t.Errorf("locales[maximize][und] = %q, want %q", got, want)
	}
	if got, want := locales["minimize"]["en-Latn-US"], "en"; got != want {
		t.Errorf("locales[minimize][en-Latn-US] = %q, want %q", got, want)
	}
	if got, want := locales["Intl.getCanonicalLocales"]["sh"], "sr-Latn"; got != want {
		t.Errorf("locales[Intl.getCanonicalLocales][sh] = %q, want %q", got, want)
	}

	gotCounts := icutest.CountExpectationsBySubtest(locales, fixtures)
	wantCounts := map[string]int{
		"icu-78/rbbitst.txt":       1,
		"icu-79/rbbitst.txt":       1,
		"format.txt":               1,
		"dtifmtts.cpp":             4,
		"maximize":                 1,
		"minimize":                 1,
		"Intl.getCanonicalLocales": 1,
	}
	if !maps.Equal(gotCounts, wantCounts) {
		t.Errorf("CountExpectationsBySubtest = %v, want %v", gotCounts, wantCounts)
	}
}

func TestParseExpectationsValidationErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
	}{
		{
			name:  "null top level",
			input: `null`,
		},
		{
			name:  "unknown group member",
			input: `[{"reason": "r", "result": "x", "extra": true, "cases": [{"fixture": "format.txt", "lines": [1]}]}]`,
		},
		{
			name:  "unknown case member",
			input: `[{"reason": "r", "result": "x", "cases": [{"fixture": "format.txt", "lines": [1], "extra": 1}]}]`,
		},
		{
			name:  "empty reason",
			input: `[{"reason": "   ", "result": "x", "cases": [{"fixture": "format.txt", "lines": [1]}]}]`,
		},
		{
			name:  "empty cases",
			input: `[{"reason": "r", "result": "x", "cases": []}]`,
		},
		{
			name:  "neither group nor case result",
			input: `[{"reason": "r", "cases": [{"fixture": "format.txt", "lines": [1]}]}]`,
		},
		{
			name:  "both group and case result",
			input: `[{"reason": "r", "result": "a", "cases": [{"fixture": "format.txt", "lines": [1], "result": "b"}]}]`,
		},
		{
			name:  "empty case",
			input: `[{"reason": "r", "result": "x", "cases": [{}]}]`,
		},
		{
			name:  "mixed fixture and operation",
			input: `[{"reason": "r", "result": "x", "cases": [{"fixture": "format.txt", "lines": [1], "operation": "maximize", "input": "und"}]}]`,
		},
		{
			name:  "fixture without lines",
			input: `[{"reason": "r", "result": "x", "cases": [{"fixture": "format.txt"}]}]`,
		},
		{
			name:  "lines without fixture",
			input: `[{"reason": "r", "result": "x", "cases": [{"lines": [1]}]}]`,
		},
		{
			name:  "unknown fixture",
			input: `[{"reason": "r", "result": "x", "cases": [{"fixture": "unknown.txt", "lines": [1]}]}]`,
		},
		{
			name:  "known prefix with empty op",
			input: `[{"reason": "r", "result": "x", "cases": [{"fixture": "tztest.cpp/", "lines": [1]}]}]`,
		},
		{
			name:  "non-positive line",
			input: `[{"reason": "r", "result": "x", "cases": [{"fixture": "format.txt", "lines": [0]}]}]`,
		},
		{
			name:  "duplicate line in same case",
			input: `[{"reason": "r", "result": "x", "cases": [{"fixture": "format.txt", "lines": [10, 10]}]}]`,
		},
		{
			name: "duplicate fixture line across groups",
			input: `[
				{"reason": "first", "result": "x", "cases": [{"fixture": "format.txt", "lines": [10]}]},
				{"reason": "second", "result": "y", "cases": [{"fixture": "format.txt", "lines": [10]}]}
			]`,
		},
		{
			name:  "operation without input",
			input: `[{"reason": "r", "result": "x", "cases": [{"operation": "maximize"}]}]`,
		},
		{
			name:  "input without operation",
			input: `[{"reason": "r", "result": "x", "cases": [{"input": "und"}]}]`,
		},
		{
			name:  "whitespace-padded input",
			input: `[{"reason": "r", "result": "x", "cases": [{"operation": "maximize", "input": " und "}]}]`,
		},
		{
			name:  "unknown operation",
			input: `[{"reason": "r", "result": "x", "cases": [{"operation": "unknown", "input": "und"}]}]`,
		},
		{
			name: "duplicate operation input",
			input: `[
				{"reason": "r", "result": "x", "cases": [
					{"operation": "maximize", "input": "und"},
					{"operation": "maximize", "input": "und"}
				]}
			]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := icutest.ParseExpectations([]byte(tc.input)); err == nil {
				t.Errorf("ParseExpectations(%s) succeeded, want error", tc.name)
			}
		})
	}
}

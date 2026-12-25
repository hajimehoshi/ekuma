// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package icutest

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"strings"
)

const expectationsFile = "internal/icutest/testdata/icu-expectations.json"

type localeExpectations map[string]map[string]string // operation to input tag to known result

type expectationGroup struct {
	Reason  string            `json:"reason"`
	Comment string            `json:"comment,omitempty"`
	Result  string            `json:"result,omitempty"`
	Cases   []expectationCase `json:"cases"`
}

type expectationCase struct {
	Fixture   string `json:"fixture,omitempty"`
	Lines     []int  `json:"lines,omitempty"`
	Operation string `json:"operation,omitempty"`
	Input     string `json:"input,omitempty"`
	Result    string `json:"result,omitempty"`
}

func readExpectationsFromFile(path string) (localeExpectations, map[string]map[int]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	locales, fixtures, err := parseExpectations(data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return locales, fixtures, nil
}

func parseExpectations(data []byte) (localeExpectations, map[string]map[int]string, error) {
	var groups []expectationGroup
	if err := json.Unmarshal(data, &groups, json.RejectUnknownMembers(true)); err != nil {
		return nil, nil, err
	}
	if groups == nil {
		return nil, nil, errors.New("expected a JSON array of expectation groups")
	}
	locales := localeExpectations{
		"maximize":                 {},
		"minimize":                 {},
		"Intl.getCanonicalLocales": {},
	}
	fixtures := map[string]map[int]string{
		"localeDisplayName.txt":                 {},
		"localeMatcherTest.txt":                 {},
		"icu-78/rbbitst.txt":                    {},
		"icu-79/rbbitst.txt":                    {},
		"format.txt":                            {},
		"numberformattestspecification.txt":     {},
		"CollationTest_NON_IGNORABLE_SHORT.txt": {},
		"CollationTest_SHIFTED_SHORT.txt":       {},
		"collationtest.txt":                     {},
	}
	for i, group := range groups {
		if strings.TrimSpace(group.Reason) == "" {
			return nil, nil, fmt.Errorf("group %d: reason must be non-empty", i)
		}
		if len(group.Cases) == 0 {
			return nil, nil, fmt.Errorf("group %d: cases must be non-empty", i)
		}
		for j, c := range group.Cases {
			hasGroupResult := group.Result != ""
			hasCaseResult := c.Result != ""
			if hasGroupResult && hasCaseResult {
				return nil, nil, fmt.Errorf("group %d case %d: result cannot be set on both group and case", i, j)
			}
			if !hasGroupResult && !hasCaseResult {
				return nil, nil, fmt.Errorf("group %d case %d: result must be set on either group or case", i, j)
			}
			result := cmp.Or(c.Result, group.Result)

			hasFixture := c.Fixture != "" || len(c.Lines) > 0
			hasOperation := c.Operation != "" || c.Input != ""
			if hasFixture && hasOperation {
				return nil, nil, fmt.Errorf("group %d case %d: cannot combine fixture/lines with operation/input", i, j)
			}
			if !hasFixture && !hasOperation {
				return nil, nil, fmt.Errorf("group %d case %d: must specify fixture/lines or operation/input", i, j)
			}

			if hasOperation {
				if c.Operation == "" {
					return nil, nil, fmt.Errorf("group %d case %d: operation must be non-empty", i, j)
				}
				if c.Input == "" || strings.TrimSpace(c.Input) != c.Input {
					return nil, nil, fmt.Errorf("group %d case %d: invalid input %q for %s", i, j, c.Input, c.Operation)
				}
				entries, ok := locales[c.Operation]
				if !ok {
					return nil, nil, fmt.Errorf("group %d case %d: unknown operation %q", i, j, c.Operation)
				}
				if _, dup := entries[c.Input]; dup {
					return nil, nil, fmt.Errorf("group %d case %d: duplicate entry for %s(%q)", i, j, c.Operation, c.Input)
				}
				entries[c.Input] = result
				continue
			}

			if c.Fixture == "" {
				return nil, nil, fmt.Errorf("group %d case %d: fixture must be non-empty", i, j)
			}
			if len(c.Lines) == 0 {
				return nil, nil, fmt.Errorf("group %d case %d: lines must be non-empty for %s", i, j, c.Fixture)
			}
			entries, ok := fixtures[c.Fixture]
			if fixture, op, hasOp := strings.Cut(c.Fixture, "/"); hasOp && op != "" && !ok {
				if isKnownFixturePrefix(fixture) {
					entries = map[int]string{}
					fixtures[c.Fixture] = entries
					ok = true
				}
			}
			if !ok {
				return nil, nil, fmt.Errorf("group %d case %d: unknown fixture %q", i, j, c.Fixture)
			}
			for _, line := range c.Lines {
				if line <= 0 {
					return nil, nil, fmt.Errorf("group %d case %d: invalid line %d for %s", i, j, line, c.Fixture)
				}
				if _, dup := entries[line]; dup {
					return nil, nil, fmt.Errorf("group %d case %d: duplicate entry for %s:%d", i, j, c.Fixture, line)
				}
				entries[line] = result
			}
		}
	}
	return locales, fixtures, nil
}

func isKnownFixturePrefix(fixture string) bool {
	switch fixture {
	case "cmsccoll.c", "cdateintervalformattest.c", "dtifmtts.cpp", "dtptngts.cpp", "udatpg_test.c",
		"DateTimeGeneratorTest.java", "dtfmttst.cpp", "tztest.cpp", "TimeZoneFormatTest.java",
		"OrdinalMonthTest.java", "caltest.cpp", "incaltst.cpp", "supplementalData.txt",
		"NumberRangeFormatterTest.java":
		return true
	default:
		return false
	}
}

func countExpectationsBySubtest(locales localeExpectations, fixtures map[string]map[int]string) map[string]int {
	counts := map[string]int{}
	for op, entries := range locales {
		if len(entries) > 0 {
			counts[op] += len(entries)
		}
	}
	for name, entries := range fixtures {
		if len(entries) == 0 {
			continue
		}
		counts[normalizeExpectationSubtest(name)] += len(entries)
	}
	return counts
}

func normalizeExpectationSubtest(name string) string {
	fixture, rest, hasSlash := strings.Cut(name, "/")
	if hasSlash && (fixture == "icu-78" || fixture == "icu-79") {
		sub, _, _ := strings.Cut(rest, "/")
		return fixture + "/" + sub
	}
	return fixture
}

func readExpectationCounts(path string) (map[string]int, error) {
	locales, fixtures, err := readExpectationsFromFile(path)
	if err != nil {
		return nil, err
	}
	return countExpectationsBySubtest(locales, fixtures), nil
}

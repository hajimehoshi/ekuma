// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package icutest_test

import (
	"encoding/csv"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/icutest"
)

var adapterSelectorRef = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*) \(([^():]+\.go)\)$`)

func parseFuncNames(t *testing.T, path string) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Errorf("parse %s: %v", path, err)
		return nil
	}
	funcs := map[string]bool{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		funcs[fn.Name.Name] = true
	}
	return funcs
}

func readTSVRecords(t *testing.T, path string) ([]string, [][]string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()

	r := csv.NewReader(f)
	r.Comma = '\t'
	header, err := r.Read()
	if err != nil {
		t.Fatalf("read %s header: %v", path, err)
	}
	records, err := r.ReadAll()
	if err != nil {
		t.Fatalf("read %s records: %v", path, err)
	}
	return header, records
}

func readExpectationCounts(t *testing.T, path string) map[string]int {
	t.Helper()
	counts, err := icutest.ReadExpectationCounts(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return counts
}

func TestUpstreamAdaptersSelectors(t *testing.T) {
	t.Parallel()
	header, records := readTSVRecords(t, "upstream-adapters.tsv")
	subtestCol := slices.Index(header, "TestICU subtest")
	selectorCol := slices.Index(header, "Go selector for runnable sections")
	diffCol := slices.Index(header, "Known differences")
	if subtestCol < 0 || selectorCol < 0 || diffCol < 0 {
		t.Fatalf("missing expected columns in header %q", header)
	}

	expectationCounts := readExpectationCounts(t, "testdata/icu-expectations.json")
	adapterSubtests := map[string]bool{}
	parsed := map[string]map[string]bool{}
	var checked int
	for _, record := range records {
		subtest := record[subtestCol]
		if adapterSubtests[subtest] {
			t.Errorf("duplicate subtest %q in upstream-adapters.tsv", subtest)
		}
		adapterSubtests[subtest] = true

		gotDiff, err := strconv.Atoi(record[diffCol])
		if err != nil {
			t.Errorf("%s: invalid Known differences %q: %v", subtest, record[diffCol], err)
		} else if wantDiff := expectationCounts[subtest]; gotDiff != wantDiff {
			t.Errorf("%s: Known differences = %d, want %d from testdata/icu-expectations.json", subtest, gotDiff, wantDiff)
		}

		for entry := range strings.SplitSeq(record[selectorCol], ", ") {
			checked++
			m := adapterSelectorRef.FindStringSubmatch(entry)
			if m == nil {
				t.Errorf("%s: invalid selector %q", subtest, entry)
				continue
			}
			funcName, fileName := m[1], m[2]
			funcs, ok := parsed[fileName]
			if !ok {
				funcs = parseFuncNames(t, fileName)
				parsed[fileName] = funcs
			}
			if funcs == nil {
				continue
			}
			if !funcs[funcName] {
				t.Errorf("%s: %s: function %s not found in %s", subtest, entry, funcName, fileName)
			}
		}
	}
	if checked == 0 {
		t.Error("verified 0 selectors in upstream-adapters.tsv")
	}
	for _, fixture := range slices.Sorted(maps.Keys(expectationCounts)) {
		if !adapterSubtests[fixture] {
			t.Errorf("testdata/icu-expectations.json fixture %q has no row in upstream-adapters.tsv", fixture)
		}
	}

	pathHeader, pathRecords := readTSVRecords(t, "upstream-paths.tsv")
	pathSubtestsCol := slices.Index(pathHeader, "TestICU subtests")
	if pathSubtestsCol < 0 {
		t.Fatalf("missing TestICU subtests column in upstream-paths.tsv header %q", pathHeader)
	}
	referenced := map[string]bool{}
	for _, record := range pathRecords {
		for name := range strings.SplitSeq(record[pathSubtestsCol], ", ") {
			if name != "-" {
				referenced[name] = true
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(adapterSubtests)) {
		if !referenced[name] {
			t.Errorf("upstream-adapters.tsv subtest %q is not referenced by upstream-paths.tsv", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(referenced)) {
		if !adapterSubtests[name] {
			t.Errorf("upstream-paths.tsv references subtest %q missing from upstream-adapters.tsv", name)
		}
	}
}

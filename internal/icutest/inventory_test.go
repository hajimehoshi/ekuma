// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package icutest_test

import (
	"encoding/csv"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var adapterSelectorRef = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*) \(([^():]+\.go):([0-9]+)\)$`)

func parseFuncStartLines(t *testing.T, path string) map[string][]int {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Errorf("parse %s: %v", path, err)
		return nil
	}
	funcs := map[string][]int{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		line := fset.Position(fn.Pos()).Line
		funcs[fn.Name.Name] = append(funcs[fn.Name.Name], line)
	}
	return funcs
}

func TestUpstreamAdaptersSelectors(t *testing.T) {
	f, err := os.Open("upstream-adapters.tsv")
	if err != nil {
		t.Fatalf("open upstream-adapters.tsv: %v", err)
	}
	defer f.Close()

	r := csv.NewReader(f)
	r.Comma = '\t'
	header, err := r.Read()
	if err != nil {
		t.Fatalf("read header: %v", err)
	}
	subtestCol := slices.Index(header, "TestICU subtest")
	selectorCol := slices.Index(header, "Go selector for runnable sections")
	if subtestCol < 0 || selectorCol < 0 {
		t.Fatalf("missing expected columns in header %q", header)
	}

	records, err := r.ReadAll()
	if err != nil {
		t.Fatalf("read records: %v", err)
	}

	parsed := map[string]map[string][]int{}
	var checked int
	for _, record := range records {
		subtest := record[subtestCol]
		for entry := range strings.SplitSeq(record[selectorCol], ", ") {
			checked++
			m := adapterSelectorRef.FindStringSubmatch(entry)
			if m == nil {
				t.Errorf("%s: invalid selector %q", subtest, entry)
				continue
			}
			funcName, fileName := m[1], m[2]
			wantLine, err := strconv.Atoi(m[3])
			if err != nil {
				t.Errorf("%s: %s: %v", subtest, entry, err)
				continue
			}
			funcs, ok := parsed[fileName]
			if !ok {
				funcs = parseFuncStartLines(t, fileName)
				parsed[fileName] = funcs
			}
			if funcs == nil {
				continue
			}
			lines, exists := funcs[funcName]
			if !exists {
				t.Errorf("%s: %s: function %s not found in %s", subtest, entry, funcName, fileName)
				continue
			}
			if !slices.Contains(lines, wantLine) {
				t.Errorf("%s: %s: %s starts at line %v, not %d", subtest, entry, funcName, lines, wantLine)
			}
		}
	}
	if checked == 0 {
		t.Error("verified 0 selectors in upstream-adapters.tsv")
	}
}

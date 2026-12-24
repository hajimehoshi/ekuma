// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ignore

// This program generates the default case mappings and final sigma properties.
package main

import (
	"bytes"
	"fmt"
	"go/format"
	"iter"
	"log"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/unicode/datafile"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
)

func records(ver unicodeversion.Version, name string) iter.Seq[[]string] {
	data, err := datafile.ReadUnicodeVersion(ver, "ucd/"+name)
	if err != nil {
		log.Fatal(err)
	}
	return func(yield func([]string) bool) {
		for line := range strings.Lines(string(data)) {
			line, _, _ = strings.Cut(line, "#")
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			fields := strings.Split(line, ";")
			for i := range fields {
				fields[i] = strings.TrimSpace(fields[i])
			}
			if !yield(fields) {
				return
			}
		}
	}
}

func codepoint(hex string) rune {
	n, err := strconv.ParseUint(hex, 16, 32)
	if err != nil || n > utf8.MaxRune {
		log.Fatalf("invalid code point %q", hex)
	}
	return rune(n)
}

type mappings map[rune]string

func (m mappings) set(r rune, field string) {
	var b strings.Builder
	for _, hex := range strings.Fields(field) {
		b.WriteRune(codepoint(hex))
	}
	if b.Len() == 0 || b.String() == string(r) {
		delete(m, r)
		return
	}
	m[r] = b.String()
}

func writeCaseTable(b *bytes.Buffer, m mappings) {
	fmt.Fprintln(b, "caseTable{")
	keys := slices.Sorted(maps.Keys(m))
	for i := 0; i < len(keys); {
		lo := keys[i]
		if m[lo] == "" {
			hi, stride := lo, rune(1)
			i++
			for i < len(keys) {
				r := keys[i]
				step := r - hi
				if step > 2 || hi != lo && step != stride || m[r] != "" {
					break
				}
				hi, stride = r, step
				i++
			}
			fmt.Fprintf(b, "{\nlo: %#x,\nhi: %#x,\nstride: %d,\n},\n", lo, hi, stride)
			continue
		}
		to, n := utf8.DecodeRuneInString(m[lo])
		if n < len(m[lo]) {
			fmt.Fprintf(b, "{\nlo: %#x,\nhi: %#x,\nstride: 1,\nexpansion: %s,\n},\n", lo, lo, strconv.Quote(m[lo]))
			i++
			continue
		}
		// Adjacent mappings with the same delta often alternate upper and lower case.
		delta := to - lo
		hi, stride := lo, rune(1)
		i++
		for i < len(keys) {
			r := keys[i]
			step := r - hi
			if step > 2 || hi != lo && step != stride || m[r] != string(r+delta) {
				break
			}
			hi, stride = r, step
			i++
		}
		fmt.Fprintf(b, "{\nlo: %#x,\nhi: %#x,\nstride: %d,\ndelta: %d,\n},\n", lo, hi, stride, delta)
	}
	fmt.Fprint(b, "}")
}

func writeMappings(b *bytes.Buffer, name string, m mappings) {
	fmt.Fprintf(b, "var %s = ", name)
	writeCaseTable(b, m)
	fmt.Fprintln(b)
}

func diffMappings(base, target mappings) mappings {
	delta := mappings{}
	for r, v := range base {
		if tv, ok := target[r]; !ok {
			delta[r] = ""
		} else if tv != v {
			delta[r] = tv
		}
	}
	for r, tv := range target {
		if _, ok := base[r]; !ok {
			delta[r] = tv
		}
	}
	return delta
}

func xorBounds(a, b []rune) []rune {
	var out []rune
	var i, j int
	for i < len(a) && j < len(b) {
		switch {
		case a[i] < b[j]:
			out = append(out, a[i])
			i++
		case b[j] < a[i]:
			out = append(out, b[j])
			j++
		default:
			i++
			j++
		}
	}
	out = append(out, a[i:]...)
	out = append(out, b[j:]...)
	return out
}

func readProperties(ver unicodeversion.Version) map[string][]rune {
	// Successive boundaries delimit half-open ranges for each property.
	properties := map[string][]rune{"Cased": nil, "Case_Ignorable": nil}
	for f := range records(ver, "DerivedCoreProperties.txt") {
		bounds, ok := properties[f[1]]
		if !ok {
			continue
		}
		first, last, ranged := strings.Cut(f[0], "..")
		lo := codepoint(first)
		hi := lo
		if ranged {
			hi = codepoint(last)
		}
		if len(bounds) > 0 && bounds[len(bounds)-1] == lo {
			bounds[len(bounds)-1] = hi + 1
		} else {
			bounds = append(bounds, lo, hi+1)
		}
		properties[f[1]] = bounds
	}
	return properties
}

func writeBoundsSlice(b *bytes.Buffer, bounds []rune) {
	fmt.Fprintln(b, "[]rune{")
	for row := range slices.Chunk(bounds, 10) {
		for _, r := range row {
			fmt.Fprintf(b, "%#x,", r)
		}
		fmt.Fprintln(b)
	}
	fmt.Fprint(b, "}")
}

func writeBounds(b *bytes.Buffer, name string, bounds []rune) {
	fmt.Fprintf(b, "var %s = ", name)
	writeBoundsSlice(b, bounds)
	fmt.Fprintln(b)
}

type versionData struct {
	upper         mappings
	lower         mappings
	cased         []rune
	caseIgnorable []rune
}

func loadVersion(ver unicodeversion.Version) versionData {
	upper, lower := mappings{}, mappings{}
	for f := range records(ver, "UnicodeData.txt") {
		r := codepoint(f[0])
		if f[12] != "" {
			upper.set(r, f[12])
		}
		if f[13] != "" {
			lower.set(r, f[13])
		}
	}
	for f := range records(ver, "SpecialCasing.txt") {
		// Locale tailoring and the Final_Sigma context are handled by their callers.
		if f[4] == "" {
			r := codepoint(f[0])
			upper.set(r, f[3])
			lower.set(r, f[1])
		}
	}
	props := readProperties(ver)
	return versionData{
		upper:         upper,
		lower:         lower,
		cased:         props["Cased"],
		caseIgnorable: props["Case_Ignorable"],
	}
}

func main() {
	all := unicodeversion.All()
	data := make([]versionData, unicodeversion.Count)
	for _, ver := range all {
		data[ver] = loadVersion(ver)
	}
	latest := unicodeversion.Latest()
	base := data[latest]

	var b bytes.Buffer
	fmt.Fprintln(&b, "// SPDX-License-Identifier: Unicode-3.0")
	fmt.Fprintln(&b, "// SPDX-FileCopyrightText: 1991-2026 Unicode, Inc.")
	fmt.Fprintf(&b, "\n// Code generated by gencase.go from Unicode %s. DO NOT EDIT.\n\npackage xstrings\n\n", strings.Join(unicodeversion.Supported(), ", "))
	fmt.Fprintln(&b, `import "github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"`)
	fmt.Fprintln(&b)
	writeMappings(&b, "upperCaseRanges", base.upper)
	writeMappings(&b, "lowerCaseRanges", base.lower)
	writeBounds(&b, "casedBounds", base.cased)
	writeBounds(&b, "caseIgnorableBounds", base.caseIgnorable)

	fmt.Fprintln(&b, "\nvar caseVersionDeltas = [unicodeversion.Count]caseDelta{")
	for _, ver := range all {
		if ver == latest {
			continue
		}
		v := data[ver]
		upperDelta := diffMappings(base.upper, v.upper)
		lowerDelta := diffMappings(base.lower, v.lower)
		casedDelta := xorBounds(base.cased, v.cased)
		ignorableDelta := xorBounds(base.caseIgnorable, v.caseIgnorable)
		fmt.Fprintf(&b, "%d: {\n", ver)
		if len(upperDelta) > 0 {
			fmt.Fprint(&b, "upper: ")
			writeCaseTable(&b, upperDelta)
			fmt.Fprintln(&b, ",")
		}
		if len(lowerDelta) > 0 {
			fmt.Fprint(&b, "lower: ")
			writeCaseTable(&b, lowerDelta)
			fmt.Fprintln(&b, ",")
		}
		if len(casedDelta) > 0 {
			fmt.Fprint(&b, "cased: ")
			writeBoundsSlice(&b, casedDelta)
			fmt.Fprintln(&b, ",")
		}
		if len(ignorableDelta) > 0 {
			fmt.Fprint(&b, "caseIgnorable: ")
			writeBoundsSlice(&b, ignorableDelta)
			fmt.Fprintln(&b, ",")
		}
		fmt.Fprintln(&b, "},")
	}
	fmt.Fprintln(&b, "}")

	src, err := format.Source(b.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("casetables.go", src, 0o644); err != nil {
		log.Fatal(err)
	}
}

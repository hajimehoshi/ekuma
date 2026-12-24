// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build ignore

// This program generates multi-version regexp property, case folding,
// uppercase mapping, and emoji sequence tables directly from UCD.
package main

import (
	"bufio"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"go/format"
	"log"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/unicode/datafile"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
)

func fetch(ver unicodeversion.Version, path string) []string {
	b, err := datafile.ReadUnicodeVersion(ver, path)
	if err != nil {
		log.Fatal(err)
	}
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		l := sc.Text()
		if i := strings.IndexByte(l, '#'); i >= 0 {
			l = l[:i]
		}
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if err := sc.Err(); err != nil {
		log.Fatal(err)
	}
	return lines
}

func fields(l string) []string {
	f := strings.Split(l, ";")
	for i := range f {
		f[i] = strings.TrimSpace(f[i])
	}
	return f
}

func codeRange(s string) (rune, rune) {
	lo, hi, ok := strings.Cut(s, "..")
	if !ok {
		hi = lo
	}
	a, err := strconv.ParseUint(lo, 16, 32)
	if err != nil {
		log.Fatal(err)
	}
	b, err := strconv.ParseUint(hi, 16, 32)
	if err != nil {
		log.Fatal(err)
	}
	return rune(a), rune(b)
}

type set map[rune]bool

func (s set) ranges() []rune {
	cs := make([]rune, 0, len(s))
	for c := range s {
		cs = append(cs, c)
	}
	slices.Sort(cs)
	var out []rune
	for _, c := range cs {
		if n := len(out); n > 0 && out[n-1]+1 == c {
			out[n-1] = c
			continue
		}
		out = append(out, c, c)
	}
	return out
}

func (s set) xor(other set) []rune {
	diff := set{}
	for c := range s {
		if !other[c] {
			diff[c] = true
		}
	}
	for c := range other {
		if !s[c] {
			diff[c] = true
		}
	}
	return diff.ranges()
}

// properties reads the binary properties of a file whose lines are "range ; Property".
func properties(ver unicodeversion.Version, path string, want map[string]bool, out map[string]set) {
	for _, l := range fetch(ver, path) {
		f := fields(l)
		if len(f) < 2 || !want[f[1]] {
			continue
		}
		lo, hi := codeRange(f[0])
		s := out[f[1]]
		if s == nil {
			s = set{}
			out[f[1]] = s
		}
		for c := lo; c <= hi; c++ {
			s[c] = true
		}
	}
}

type versionTables struct {
	gcAliases              map[string]string
	scriptAliases          map[string]string
	categories             map[string]set
	scripts                map[string]set
	scriptExtensions       map[string]set
	scriptExtensionsListed set
	binaryProperties       map[string]set
	simpleFoldPairs        [][2]rune
	simpleUpperPairs       [][2]rune
	noUpperSingle          set
	stringProperties       map[string][]string
}

var propListWant = map[string]bool{
	"ASCII_Hex_Digit":         true,
	"Bidi_Control":            true,
	"Dash":                    true,
	"Deprecated":              true,
	"Diacritic":               true,
	"Extender":                true,
	"Hex_Digit":               true,
	"IDS_Binary_Operator":     true,
	"IDS_Trinary_Operator":    true,
	"Ideographic":             true,
	"Join_Control":            true,
	"Logical_Order_Exception": true,
	"Noncharacter_Code_Point": true,
	"Pattern_Syntax":          true,
	"Pattern_White_Space":     true,
	"Quotation_Mark":          true,
	"Radical":                 true,
	"Regional_Indicator":      true,
	"Sentence_Terminal":       true,
	"Soft_Dotted":             true,
	"Terminal_Punctuation":    true,
	"Unified_Ideograph":       true,
	"Variation_Selector":      true,
	"White_Space":             true,
}

var derivedCoreWant = map[string]bool{
	"Alphabetic":                   true,
	"Lowercase":                    true,
	"Uppercase":                    true,
	"Math":                         true,
	"Cased":                        true,
	"Case_Ignorable":               true,
	"Changes_When_Lowercased":      true,
	"Changes_When_Uppercased":      true,
	"Changes_When_Titlecased":      true,
	"Changes_When_Casefolded":      true,
	"Changes_When_Casemapped":      true,
	"ID_Start":                     true,
	"ID_Continue":                  true,
	"XID_Start":                    true,
	"XID_Continue":                 true,
	"Default_Ignorable_Code_Point": true,
	"Grapheme_Extend":              true,
	"Grapheme_Base":                true,
}

var emojiDataWant = map[string]bool{
	"Emoji":                 true,
	"Emoji_Presentation":    true,
	"Emoji_Modifier":        true,
	"Emoji_Modifier_Base":   true,
	"Emoji_Component":       true,
	"Extended_Pictographic": true,
}

func buildVersionTables(ver unicodeversion.Version) *versionTables {
	t := &versionTables{
		gcAliases:              map[string]string{},
		scriptAliases:          map[string]string{},
		categories:             map[string]set{},
		scripts:                map[string]set{},
		scriptExtensions:       map[string]set{},
		scriptExtensionsListed: set{},
		binaryProperties:       map[string]set{},
		noUpperSingle:          set{},
		stringProperties:       map[string][]string{},
	}

	// Aliases of the values of General_Category and Script.
	for _, l := range fetch(ver, "ucd/PropertyValueAliases.txt") {
		f := fields(l)
		switch f[0] {
		case "gc":
			for _, a := range f[1:] {
				t.gcAliases[a] = f[1]
			}
		case "sc":
			for _, a := range f[1:] {
				t.scriptAliases[a] = f[2]
			}
		}
	}

	// General_Category leaf categories from DerivedGeneralCategory.txt.
	for _, l := range fetch(ver, "ucd/extracted/DerivedGeneralCategory.txt") {
		f := fields(l)
		if len(f) < 2 {
			continue
		}
		lo, hi := codeRange(f[0])
		cat := f[1]
		s := t.categories[cat]
		if s == nil {
			s = set{}
			t.categories[cat] = s
		}
		for c := lo; c <= hi; c++ {
			s[c] = true
		}
	}
	if len(t.categories) != 30 {
		log.Fatalf("Unicode %s: expected 30 leaf general categories, got %d", ver, len(t.categories))
	}

	// Script from Scripts.txt.
	for _, l := range fetch(ver, "ucd/Scripts.txt") {
		f := fields(l)
		if len(f) < 2 {
			continue
		}
		lo, hi := codeRange(f[0])
		sc := f[1]
		s := t.scripts[sc]
		if s == nil {
			s = set{}
			t.scripts[sc] = s
		}
		for c := lo; c <= hi; c++ {
			s[c] = true
		}
	}

	// Binary properties from PropList, DerivedCoreProperties, DerivedNormalizationProps,
	// DerivedBinaryProperties, and emoji-data.
	properties(ver, "ucd/PropList.txt", propListWant, t.binaryProperties)
	properties(ver, "ucd/DerivedCoreProperties.txt", derivedCoreWant, t.binaryProperties)
	properties(ver, "ucd/DerivedNormalizationProps.txt", map[string]bool{"Changes_When_NFKC_Casefolded": true}, t.binaryProperties)
	properties(ver, "ucd/extracted/DerivedBinaryProperties.txt", map[string]bool{"Bidi_Mirrored": true}, t.binaryProperties)
	properties(ver, "ucd/emoji/emoji-data.txt", emojiDataWant, t.binaryProperties)

	wantTotal := len(propListWant) + len(derivedCoreWant) + 2 + len(emojiDataWant)
	if len(t.binaryProperties) != wantTotal {
		log.Fatalf("Unicode %s: expected %d binary properties, got %d", ver, wantTotal, len(t.binaryProperties))
	}

	// Script_Extensions: the characters whose extensions differ from their script.
	for _, l := range fetch(ver, "ucd/ScriptExtensions.txt") {
		f := fields(l)
		lo, hi := codeRange(f[0])
		for c := lo; c <= hi; c++ {
			t.scriptExtensionsListed[c] = true
		}
		for _, short := range strings.Fields(f[1]) {
			long := t.scriptAliases[short]
			if long == "" {
				log.Fatalf("Unicode %s: unknown script %s", ver, short)
			}
			s := t.scriptExtensions[long]
			if s == nil {
				s = set{}
				t.scriptExtensions[long] = s
			}
			for c := lo; c <= hi; c++ {
				s[c] = true
			}
		}
	}

	// C and S rows map single characters to their default simple folds.
	for _, l := range fetch(ver, "ucd/CaseFolding.txt") {
		f := fields(l)
		if f[1] == "C" || f[1] == "S" {
			from, _ := codeRange(f[0])
			to, _ := codeRange(f[2])
			t.simpleFoldPairs = append(t.simpleFoldPairs, [2]rune{from, to})
		}
	}
	slices.SortFunc(t.simpleFoldPairs, func(a, b [2]rune) int {
		if a[0] != b[0] {
			return int(a[0] - b[0])
		}
		return int(a[1] - b[1])
	})

	// Simple uppercase mappings from UnicodeData.txt (field 12).
	simpleUpperMap := map[rune]rune{}
	for _, l := range fetch(ver, "ucd/UnicodeData.txt") {
		f := fields(l)
		if len(f) < 13 || f[12] == "" {
			continue
		}
		from, _ := codeRange(f[0])
		to, _ := codeRange(f[12])
		if from != to {
			simpleUpperMap[from] = to
			t.simpleUpperPairs = append(t.simpleUpperPairs, [2]rune{from, to})
		}
	}
	slices.SortFunc(t.simpleUpperPairs, func(a, b [2]rune) int {
		if a[0] != b[0] {
			return int(a[0] - b[0])
		}
		return int(a[1] - b[1])
	})

	// Unconditional multi-character uppercase mappings from SpecialCasing.txt.
	// Only code points that also have a simple uppercase mapping need exclusion from canonUCS2.
	for _, l := range fetch(ver, "ucd/SpecialCasing.txt") {
		f := fields(l)
		if len(f) < 4 {
			continue
		}
		if len(f) >= 5 && f[4] != "" {
			continue
		}
		if len(strings.Fields(f[3])) <= 1 {
			continue
		}
		c, _ := codeRange(f[0])
		if _, ok := simpleUpperMap[c]; ok {
			t.noUpperSingle[c] = true
		}
	}

	// Properties of strings.
	for _, file := range []string{"emoji-sequences.txt", "emoji-zwj-sequences.txt"} {
		for _, l := range fetch(ver, "emoji/"+file) {
			f := fields(l)
			if len(f) < 2 {
				continue
			}
			prop := f[1]
			if strings.Contains(f[0], "..") {
				lo, hi := codeRange(f[0])
				for c := lo; c <= hi; c++ {
					t.stringProperties[prop] = append(t.stringProperties[prop], string(c))
				}
				continue
			}
			var s []rune
			for _, h := range strings.Fields(f[0]) {
				v, err := strconv.ParseUint(h, 16, 32)
				if err != nil {
					log.Fatal(err)
				}
				s = append(s, rune(v))
			}
			t.stringProperties[prop] = append(t.stringProperties[prop], string(s))
		}
	}

	return t
}

type encoder struct {
	buf []byte
}

func (e *encoder) uvarint(v uint64) {
	e.buf = binary.AppendUvarint(e.buf, v)
}

func (e *encoder) varint(v int64) {
	e.buf = binary.AppendVarint(e.buf, v)
}

func (e *encoder) str(s string) {
	e.uvarint(uint64(len(s)))
	e.buf = append(e.buf, s...)
}

func (e *encoder) stringMap(m map[string]string) {
	keys := sortedKeys(m)
	e.uvarint(uint64(len(keys)))
	for _, k := range keys {
		e.str(k)
		e.str(m[k])
	}
}

func (e *encoder) stringMapDelta(base, ver map[string]string) {
	var removed []string
	for k := range base {
		if _, ok := ver[k]; !ok {
			removed = append(removed, k)
		}
	}
	sort.Strings(removed)
	var changed [][2]string
	for k, v := range ver {
		if bv, ok := base[k]; !ok || bv != v {
			changed = append(changed, [2]string{k, v})
		}
	}
	slices.SortFunc(changed, func(a, b [2]string) int {
		return strings.Compare(a[0], b[0])
	})
	e.uvarint(uint64(len(removed)))
	for _, k := range removed {
		e.str(k)
	}
	e.uvarint(uint64(len(changed)))
	for _, kv := range changed {
		e.str(kv[0])
		e.str(kv[1])
	}
}

func (e *encoder) charSet(rs []rune) {
	n := len(rs) / 2
	e.uvarint(uint64(n))
	var prev rune
	for i := 0; i < len(rs); i += 2 {
		lo, hi := rs[i], rs[i+1]
		e.uvarint(uint64(lo - prev))
		e.uvarint(uint64(hi - lo))
		prev = hi
	}
}

func (e *encoder) charSetMap(m map[string]set) {
	keys := sortedKeys(m)
	e.uvarint(uint64(len(keys)))
	for _, k := range keys {
		e.str(k)
		e.charSet(m[k].ranges())
	}
}

func (e *encoder) charSetMapDelta(base, ver map[string]set) {
	var removed []string
	for k := range base {
		if _, ok := ver[k]; !ok {
			removed = append(removed, k)
		}
	}
	sort.Strings(removed)
	type entry struct {
		key  string
		diff []rune
	}
	var changed []entry
	for _, k := range sortedKeys(ver) {
		diff := base[k].xor(ver[k])
		if len(diff) > 0 {
			changed = append(changed, entry{key: k, diff: diff})
		}
	}
	e.uvarint(uint64(len(removed)))
	for _, k := range removed {
		e.str(k)
	}
	e.uvarint(uint64(len(changed)))
	for _, ent := range changed {
		e.str(ent.key)
		e.charSet(ent.diff)
	}
}

func (e *encoder) runePairs(pairs [][2]rune) {
	e.uvarint(uint64(len(pairs)))
	var prev rune
	for _, p := range pairs {
		e.uvarint(uint64(p[0] - prev))
		e.varint(int64(p[1] - p[0]))
		prev = p[0]
	}
}

func (e *encoder) runePairsDelta(base, ver [][2]rune) {
	baseMap := make(map[[2]rune]bool, len(base))
	for _, p := range base {
		baseMap[p] = true
	}
	verMap := make(map[[2]rune]bool, len(ver))
	for _, p := range ver {
		verMap[p] = true
	}
	var removed, added [][2]rune
	for _, p := range base {
		if !verMap[p] {
			removed = append(removed, p)
		}
	}
	for _, p := range ver {
		if !baseMap[p] {
			added = append(added, p)
		}
	}
	e.runePairs(removed)
	e.runePairs(added)
}

func (e *encoder) stringSliceMap(m map[string][]string) {
	keys := sortedKeys(m)
	e.uvarint(uint64(len(keys)))
	for _, k := range keys {
		e.str(k)
		list := m[k]
		e.uvarint(uint64(len(list)))
		for _, s := range list {
			e.str(s)
		}
	}
}

func (e *encoder) stringSliceMapDelta(base, ver map[string][]string) {
	var removedKeys []string
	for k := range base {
		if _, ok := ver[k]; !ok {
			removedKeys = append(removedKeys, k)
		}
	}
	sort.Strings(removedKeys)
	type entry struct {
		key     string
		removed []string
		added   []string
	}
	var changed []entry
	for _, k := range sortedKeys(ver) {
		bSet := make(map[string]bool, len(base[k]))
		for _, s := range base[k] {
			bSet[s] = true
		}
		vSet := make(map[string]bool, len(ver[k]))
		for _, s := range ver[k] {
			vSet[s] = true
		}
		var rem, add []string
		for _, s := range base[k] {
			if !vSet[s] {
				rem = append(rem, s)
			}
		}
		for _, s := range ver[k] {
			if !bSet[s] {
				add = append(add, s)
			}
		}
		if len(rem) > 0 || len(add) > 0 {
			changed = append(changed, entry{key: k, removed: rem, added: add})
		}
	}
	e.uvarint(uint64(len(removedKeys)))
	for _, k := range removedKeys {
		e.str(k)
	}
	e.uvarint(uint64(len(changed)))
	for _, ent := range changed {
		e.str(ent.key)
		e.uvarint(uint64(len(ent.removed)))
		for _, s := range ent.removed {
			e.str(s)
		}
		e.uvarint(uint64(len(ent.added)))
		for _, s := range ent.added {
			e.str(s)
		}
	}
}

func deflateBytes(raw []byte) []byte {
	var out bytes.Buffer
	w, err := flate.NewWriter(&out, flate.BestCompression)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := w.Write(raw); err != nil {
		log.Fatal(err)
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	return out.Bytes()
}

func encodeBase(t *versionTables) []byte {
	var e encoder
	e.stringMap(t.gcAliases)
	e.stringMap(t.scriptAliases)
	e.charSetMap(t.categories)
	e.charSetMap(t.scripts)
	e.charSetMap(t.scriptExtensions)
	e.charSet(t.scriptExtensionsListed.ranges())
	e.charSetMap(t.binaryProperties)
	e.runePairs(t.simpleFoldPairs)
	e.runePairs(t.simpleUpperPairs)
	e.charSet(t.noUpperSingle.ranges())
	e.stringSliceMap(t.stringProperties)
	return deflateBytes(e.buf)
}

func encodeDelta(base, ver *versionTables) []byte {
	var e encoder
	e.stringMapDelta(base.gcAliases, ver.gcAliases)
	e.stringMapDelta(base.scriptAliases, ver.scriptAliases)
	e.charSetMapDelta(base.categories, ver.categories)
	e.charSetMapDelta(base.scripts, ver.scripts)
	e.charSetMapDelta(base.scriptExtensions, ver.scriptExtensions)
	e.charSet(base.scriptExtensionsListed.xor(ver.scriptExtensionsListed))
	e.charSetMapDelta(base.binaryProperties, ver.binaryProperties)
	e.runePairsDelta(base.simpleFoldPairs, ver.simpleFoldPairs)
	e.runePairsDelta(base.simpleUpperPairs, ver.simpleUpperPairs)
	e.charSet(base.noUpperSingle.xor(ver.noUpperSingle))
	e.stringSliceMapDelta(base.stringProperties, ver.stringProperties)
	return deflateBytes(e.buf)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func writeStringLiteral(b *bytes.Buffer, data []byte) {
	const chunk = 64
	if len(data) == 0 {
		b.WriteString(`""`)
		return
	}
	for i := 0; i < len(data); i += chunk {
		if i > 0 {
			b.WriteString(" +\n\t")
		}
		end := min(i+chunk, len(data))
		b.WriteString(strconv.Quote(string(data[i:end])))
	}
}

func main() {
	all := unicodeversion.All()
	tables := make([]*versionTables, unicodeversion.Count)
	for _, ver := range all {
		tables[ver] = buildVersionTables(ver)
	}

	latest := unicodeversion.Latest()
	baseBlob := encodeBase(tables[latest])
	log.Printf("base Unicode %s: %d bytes deflated", latest, len(baseBlob))

	var b bytes.Buffer
	b.WriteString("// SPDX-License-Identifier: Unicode-3.0\n// SPDX-FileCopyrightText: 1991-2026 Unicode, Inc.\n\n")
	b.WriteString("// Code generated by gentable.go from UCD " + strings.Join(unicodeversion.Supported(), ", ") + ". DO NOT EDIT.\n\n")
	b.WriteString("package regexp\n\n")
	b.WriteString("import \"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion\"\n\n")
	b.WriteString("const baseTableData = ")
	writeStringLiteral(&b, baseBlob)
	b.WriteString("\n\n")
	b.WriteString("var deltaTableData = [unicodeversion.Count]string{\n")
	for _, ver := range all {
		if ver == latest {
			continue
		}
		deltaBlob := encodeDelta(tables[latest], tables[ver])
		log.Printf("delta Unicode %s (from %s): %d bytes deflated", ver, latest, len(deltaBlob))
		fmt.Fprintf(&b, "\t%d: ", ver)
		writeStringLiteral(&b, deltaBlob)
		b.WriteString(",\n")
	}
	b.WriteString("}\n")

	src, err := format.Source(b.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("tables.go", src, 0o644); err != nil {
		log.Fatal(err)
	}
}

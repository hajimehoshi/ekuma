// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:generate go run gentable.go

package regexp

import (
	"slices"
	"strings"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
)

// binaryAliases maps the names of the binary properties that property escapes accept,
// with their aliases, to their long names.
var binaryAliases = map[string]string{
	"ASCII":                        "ASCII",
	"ASCII_Hex_Digit":              "ASCII_Hex_Digit",
	"AHex":                         "ASCII_Hex_Digit",
	"Alphabetic":                   "Alphabetic",
	"Alpha":                        "Alphabetic",
	"Any":                          "Any",
	"Assigned":                     "Assigned",
	"Bidi_Control":                 "Bidi_Control",
	"Bidi_C":                       "Bidi_Control",
	"Bidi_Mirrored":                "Bidi_Mirrored",
	"Bidi_M":                       "Bidi_Mirrored",
	"Case_Ignorable":               "Case_Ignorable",
	"CI":                           "Case_Ignorable",
	"Cased":                        "Cased",
	"Changes_When_Casefolded":      "Changes_When_Casefolded",
	"CWCF":                         "Changes_When_Casefolded",
	"Changes_When_Casemapped":      "Changes_When_Casemapped",
	"CWCM":                         "Changes_When_Casemapped",
	"Changes_When_Lowercased":      "Changes_When_Lowercased",
	"CWL":                          "Changes_When_Lowercased",
	"Changes_When_NFKC_Casefolded": "Changes_When_NFKC_Casefolded",
	"CWKCF":                        "Changes_When_NFKC_Casefolded",
	"Changes_When_Titlecased":      "Changes_When_Titlecased",
	"CWT":                          "Changes_When_Titlecased",
	"Changes_When_Uppercased":      "Changes_When_Uppercased",
	"CWU":                          "Changes_When_Uppercased",
	"Dash":                         "Dash",
	"Default_Ignorable_Code_Point": "Default_Ignorable_Code_Point",
	"DI":                           "Default_Ignorable_Code_Point",
	"Deprecated":                   "Deprecated",
	"Dep":                          "Deprecated",
	"Diacritic":                    "Diacritic",
	"Dia":                          "Diacritic",
	"Emoji":                        "Emoji",
	"Emoji_Component":              "Emoji_Component",
	"EComp":                        "Emoji_Component",
	"Emoji_Modifier":               "Emoji_Modifier",
	"EMod":                         "Emoji_Modifier",
	"Emoji_Modifier_Base":          "Emoji_Modifier_Base",
	"EBase":                        "Emoji_Modifier_Base",
	"Emoji_Presentation":           "Emoji_Presentation",
	"EPres":                        "Emoji_Presentation",
	"Extended_Pictographic":        "Extended_Pictographic",
	"ExtPict":                      "Extended_Pictographic",
	"Extender":                     "Extender",
	"Ext":                          "Extender",
	"Grapheme_Base":                "Grapheme_Base",
	"Gr_Base":                      "Grapheme_Base",
	"Grapheme_Extend":              "Grapheme_Extend",
	"Gr_Ext":                       "Grapheme_Extend",
	"Hex_Digit":                    "Hex_Digit",
	"Hex":                          "Hex_Digit",
	"IDS_Binary_Operator":          "IDS_Binary_Operator",
	"IDSB":                         "IDS_Binary_Operator",
	"IDS_Trinary_Operator":         "IDS_Trinary_Operator",
	"IDST":                         "IDS_Trinary_Operator",
	"ID_Continue":                  "ID_Continue",
	"IDC":                          "ID_Continue",
	"ID_Start":                     "ID_Start",
	"IDS":                          "ID_Start",
	"Ideographic":                  "Ideographic",
	"Ideo":                         "Ideographic",
	"Join_Control":                 "Join_Control",
	"Join_C":                       "Join_Control",
	"Logical_Order_Exception":      "Logical_Order_Exception",
	"LOE":                          "Logical_Order_Exception",
	"Lowercase":                    "Lowercase",
	"Lower":                        "Lowercase",
	"Math":                         "Math",
	"Noncharacter_Code_Point":      "Noncharacter_Code_Point",
	"NChar":                        "Noncharacter_Code_Point",
	"Pattern_Syntax":               "Pattern_Syntax",
	"Pat_Syn":                      "Pattern_Syntax",
	"Pattern_White_Space":          "Pattern_White_Space",
	"Pat_WS":                       "Pattern_White_Space",
	"Quotation_Mark":               "Quotation_Mark",
	"QMark":                        "Quotation_Mark",
	"Radical":                      "Radical",
	"Regional_Indicator":           "Regional_Indicator",
	"RI":                           "Regional_Indicator",
	"Sentence_Terminal":            "Sentence_Terminal",
	"STerm":                        "Sentence_Terminal",
	"Soft_Dotted":                  "Soft_Dotted",
	"SD":                           "Soft_Dotted",
	"Terminal_Punctuation":         "Terminal_Punctuation",
	"Term":                         "Terminal_Punctuation",
	"Unified_Ideograph":            "Unified_Ideograph",
	"UIdeo":                        "Unified_Ideograph",
	"Uppercase":                    "Uppercase",
	"Upper":                        "Uppercase",
	"Variation_Selector":           "Variation_Selector",
	"VS":                           "Variation_Selector",
	"White_Space":                  "White_Space",
	"WSpace":                       "White_Space",
	"space":                        "White_Space",
	"XID_Continue":                 "XID_Continue",
	"XIDC":                         "XID_Continue",
	"XID_Start":                    "XID_Start",
	"XIDS":                         "XID_Start",
}

// stringPropertyNames are the properties of strings that property escapes accept with the v flag.
var stringPropertyNames = map[string]bool{
	"Basic_Emoji":                 true,
	"Emoji_Keycap_Sequence":       true,
	"RGI_Emoji_Modifier_Sequence": true,
	"RGI_Emoji_Flag_Sequence":     true,
	"RGI_Emoji_Tag_Sequence":      true,
	"RGI_Emoji_ZWJ_Sequence":      true,
	"RGI_Emoji":                   true,
}

// rgiEmojiComponents lists the properties of strings whose union is RGI_Emoji, in a fixed order.
var rgiEmojiComponents = []string{
	"Basic_Emoji",
	"Emoji_Keycap_Sequence",
	"RGI_Emoji_Modifier_Sequence",
	"RGI_Emoji_Flag_Sequence",
	"RGI_Emoji_Tag_Sequence",
	"RGI_Emoji_ZWJ_Sequence",
}

type stringPropKey struct {
	name   string
	folded bool
}

// stringPropData holds the precomputed characters and sorted multi-rune strings of a string
// property, optionally closed under Unicode case folding.
type stringPropData struct {
	set        charSet
	strs       strSet
	sorted     [][]rune
	totalRunes int
	hasEmpty   bool
}

var majorCategories = map[string][]string{
	"L":  {"Lu", "Ll", "Lt", "Lm", "Lo"},
	"LC": {"Lu", "Ll", "Lt"},
	"M":  {"Mn", "Mc", "Me"},
	"N":  {"Nd", "Nl", "No"},
	"P":  {"Pc", "Pd", "Ps", "Pe", "Pi", "Pf", "Po"},
	"S":  {"Sm", "Sc", "Sk", "So"},
	"Z":  {"Zs", "Zl", "Zp"},
	"C":  {"Cc", "Cf", "Cs", "Co", "Cn"},
}

var (
	propCache           [unicodeversion.Count]map[string]charSet
	propCacheMu         sync.RWMutex
	stringPropCache     [unicodeversion.Count]map[string][][]rune
	stringPropDataCache [unicodeversion.Count]map[stringPropKey]*stringPropData
	stringPropCacheMu   sync.RWMutex
)

func getCachedProperty(ver unicodeversion.Version, key string) (charSet, bool) {
	if len(key) > 2*maxPropertyWordLen+1 {
		return nil, false
	}
	propCacheMu.RLock()
	defer propCacheMu.RUnlock()
	s, ok := propCache[ver][key]
	return s, ok
}

func putCachedProperty(ver unicodeversion.Version, key string, s charSet) charSet {
	if len(key) > 2*maxPropertyWordLen+1 {
		return s
	}
	propCacheMu.Lock()
	defer propCacheMu.Unlock()
	if propCache[ver] == nil {
		propCache[ver] = map[string]charSet{}
	}
	if existing, ok := propCache[ver][key]; ok {
		return existing
	}
	//ekuma:bounded-stdlib key length bounded to 2*maxPropertyWordLen+1
	propCache[ver][strings.Clone(key)] = s
	return s
}

// lookupProperty returns the characters of \p{name=value}, or of \p{name} when value is empty.
func lookupProperty(ver unicodeversion.Version, name, value string) (charSet, bool) {
	//ekuma:bounded-alloc name and value each bounded to maxPropertyWordLen (64 bytes)
	key := name + "=" + value
	if s, ok := getCachedProperty(ver, key); ok {
		return s, true
	}
	s, ok := computeProperty(ver, name, value)
	if !ok {
		return nil, false
	}
	return putCachedProperty(ver, key, s), true
}

func computeProperty(ver unicodeversion.Version, name, value string) (charSet, bool) {
	if value != "" {
		switch name {
		case "General_Category", "gc":
			return generalCategory(ver, value)
		case "Script", "sc":
			return script(ver, value, false)
		case "Script_Extensions", "scx":
			return script(ver, value, true)
		}
		return nil, false
	}
	if s, ok := generalCategory(ver, name); ok {
		return s, true
	}
	if len(name) > maxPropertyWordLen {
		return nil, false
	}
	long, ok := binaryAliases[name]
	if !ok {
		return nil, false
	}
	d := getVersionTables(ver)
	switch long {
	case "ASCII":
		return charSet{0, 0x7F}, true
	case "Any":
		return charSet{0, maxRune}, true
	case "Assigned":
		return d.categories["Cn"].complement(maxRune, poll.Bounded), true
	}
	//ekuma:bounded-stdlib long is a canonical Unicode property name from binaryAliases
	if s, ok := d.binaryProperties[long]; ok {
		return s, true
	}
	return nil, false
}

func generalCategory(ver unicodeversion.Version, value string) (charSet, bool) {
	if len(value) > maxPropertyWordLen {
		return nil, false
	}
	d := getVersionTables(ver)
	short, ok := d.gcAliases[value]
	if !ok {
		return nil, false
	}
	//ekuma:bounded-stdlib short is a 1-2 byte General_Category code from d.gcAliases
	if members, ok := majorCategories[short]; ok {
		var s charSet
		//ekuma:bounded-loop unions at most 7 leaf general categories for a major category
		for _, c := range members {
			//ekuma:bounded-stdlib c is a 2-byte General_Category code from majorCategories
			s = s.union(d.categories[c])
		}
		return s, true
	}
	//ekuma:bounded-stdlib short is a 1-2 byte General_Category code from d.gcAliases
	s, ok := d.categories[short]
	if !ok {
		return nil, false
	}
	return s, true
}

func script(ver unicodeversion.Version, value string, extensions bool) (charSet, bool) {
	if len(value) > maxPropertyWordLen {
		return nil, false
	}
	d := getVersionTables(ver)
	long, ok := d.scriptAliases[value]
	if !ok {
		return nil, false
	}
	var s charSet
	switch long {
	case "Unknown":
		var all charSet
		//ekuma:bounded-loop iterates fixed static Unicode script table
		for _, t := range d.scripts {
			all = poll.AppendSlice(poll.Bounded, all, t...)
		}
		s = all.normalize(poll.Bounded).complement(maxRune, poll.Bounded)
	case "Katakana_Or_Hiragana":
	default:
		var found bool
		//ekuma:bounded-stdlib long is a canonical Unicode script name from d.scriptAliases
		s, found = d.scripts[long]
		if !found {
			return nil, false
		}
	}
	if extensions {
		//ekuma:bounded-stdlib long is a canonical Unicode script name from d.scriptAliases
		s = s.subtract(d.scriptExtensionsListed, poll.Bounded).union(d.scriptExtensions[long])
	}
	return s, true
}

func getCachedStringPropertyData(ver unicodeversion.Version, key stringPropKey) (*stringPropData, bool) {
	stringPropCacheMu.RLock()
	defer stringPropCacheMu.RUnlock()
	data, ok := stringPropDataCache[ver][key]
	return data, ok
}

func getCachedRawStringProperty(ver unicodeversion.Version, name string) ([][]rune, bool) {
	if len(name) > maxPropertyWordLen {
		return nil, false
	}
	stringPropCacheMu.RLock()
	defer stringPropCacheMu.RUnlock()
	raw, ok := stringPropCache[ver][name]
	return raw, ok
}

func putCachedRawStringProperty(ver unicodeversion.Version, name string, raw [][]rune) [][]rune {
	if len(name) > maxPropertyWordLen {
		return raw
	}
	stringPropCacheMu.Lock()
	defer stringPropCacheMu.Unlock()
	if stringPropCache[ver] == nil {
		stringPropCache[ver] = map[string][][]rune{}
	}
	if existing, ok := stringPropCache[ver][name]; ok {
		return existing
	}
	//ekuma:bounded-stdlib name length bounded to maxPropertyWordLen
	stringPropCache[ver][strings.Clone(name)] = raw
	return raw
}

func putCachedStringPropertyData(ver unicodeversion.Version, key stringPropKey, data *stringPropData) *stringPropData {
	stringPropCacheMu.Lock()
	defer stringPropCacheMu.Unlock()
	if stringPropDataCache[ver] == nil {
		stringPropDataCache[ver] = map[stringPropKey]*stringPropData{}
	}
	if existing, ok := stringPropDataCache[ver][key]; ok {
		return existing
	}
	//ekuma:bounded-stdlib clones short Unicode property name key for bounded cache
	key.name = strings.Clone(key.name)
	stringPropDataCache[ver][key] = data
	return data
}

// lookupStringPropertyData returns the precomputed characters and sorted multi-rune strings of
// the property of strings name. The caller must not modify the returned data.
func lookupStringPropertyData(ver unicodeversion.Version, name string, folded bool) (*stringPropData, bool) {
	if len(name) > maxPropertyWordLen {
		return nil, false
	}
	if !stringPropertyNames[name] {
		return nil, false
	}
	key := stringPropKey{
		name:   name,
		folded: folded,
	}
	if data, ok := getCachedStringPropertyData(ver, key); ok {
		return data, true
	}
	raw, ok := getCachedRawStringProperty(ver, name)
	if !ok {
		raw = putCachedRawStringProperty(ver, name, computeStringProperty(ver, name))
	}
	var v classValue
	var pacer poll.Pacer
	//ekuma:bounded-loop cached per (ver, name, folded) over the fixed set of 7 Unicode properties of strings
	for _, s := range raw {
		if folded && len(s) != 1 {
			//ekuma:bounded-alloc builds cached static Unicode string property data
			f := make([]rune, len(s))
			//ekuma:bounded-loop cached per (ver, name, folded) over the fixed set of 7 Unicode properties of strings
			for i, c := range s {
				f[i] = canonUnicode(ver, c)
			}
			v.addString(f, poll.Noop{}, &pacer)
			continue
		}
		v.addString(s, poll.Noop{}, &pacer)
	}
	pacer.Flush(poll.Noop{})
	v.set = v.set.normalize(poll.Bounded)
	if folded {
		v.set = foldClosure(poll.Bounded, ver, v.set, true)
	}
	var sorted [][]rune
	var totalRunes int
	var hasEmpty bool
	if v.strs.len() > 0 {
		//ekuma:bounded-alloc builds cached static Unicode string property data
		sorted = make([][]rune, 0, v.strs.len())
		//ekuma:bounded-loop cached per (ver, name, folded) over the fixed set of 7 Unicode properties of strings
		for _, s := range v.strs.short {
			sorted = append(sorted, s)
			if len(s) == 0 {
				hasEmpty = true
			} else {
				totalRunes += len(s)
			}
		}
		//ekuma:bounded-loop cached per (ver, name, folded) over the fixed set of 7 Unicode properties of strings
		for _, bucket := range v.strs.large {
			//ekuma:bounded-loop cached per (ver, name, folded) over the fixed set of 7 Unicode properties of strings
			for _, s := range bucket {
				sorted = append(sorted, s)
				if len(s) == 0 {
					hasEmpty = true
				} else {
					totalRunes += len(s)
				}
			}
		}
		//ekuma:bounded-stdlib sorts and deduplicates static Unicode property-of-strings table
		slices.SortStableFunc(sorted, func(a, b []rune) int {
			if len(a) != len(b) {
				return len(b) - len(a)
			}
			//ekuma:bounded-stdlib sorts and deduplicates static Unicode property-of-strings table
			return slices.Compare(a, b)
		})
	}
	data := &stringPropData{
		set:        v.set,
		strs:       v.strs,
		sorted:     sorted,
		totalRunes: totalRunes,
		hasEmpty:   hasEmpty,
	}
	return putCachedStringPropertyData(ver, key, data), true
}

func computeStringProperty(ver unicodeversion.Version, name string) [][]rune {
	if len(name) > maxPropertyWordLen {
		return nil
	}
	d := getVersionTables(ver)
	if name == "RGI_Emoji" {
		total := 0
		for _, n := range rgiEmojiComponents {
			//ekuma:bounded-stdlib n is a static RGI_Emoji component property name
			total += len(d.stringProperties[n])
		}
		//ekuma:bounded-alloc builds cached static Unicode string property data
		out := make([][]rune, 0, total)
		for _, n := range rgiEmojiComponents {
			//ekuma:bounded-loop cached over the fixed set of 7 Unicode properties of strings
			//ekuma:bounded-stdlib n is a static RGI_Emoji component property name
			for _, s := range d.stringProperties[n] {
				out = append(out, []rune(s))
			}
		}
		return out
	}
	list := d.stringProperties[name]
	//ekuma:bounded-alloc builds cached static Unicode string property data
	out := make([][]rune, 0, len(list))
	//ekuma:bounded-loop cached over the fixed set of 7 Unicode properties of strings
	for _, s := range list {
		out = append(out, []rune(s))
	}
	return out
}

// IsIDStart reports whether r has the Unicode ID_Start property in ver.
func IsIDStart(ver unicodeversion.Version, r rune) bool {
	if r < 0x80 {
		return 'A' <= r && r <= 'Z' || 'a' <= r && r <= 'z'
	}
	return getVersionTables(ver).idStart.has(r)
}

// IsIDContinue reports whether r has the Unicode ID_Continue property in ver.
func IsIDContinue(ver unicodeversion.Version, r rune) bool {
	if r < 0x80 {
		return '0' <= r && r <= '9' || 'A' <= r && r <= 'Z' || r == '_' || 'a' <= r && r <= 'z'
	}
	return getVersionTables(ver).idContinue.has(r)
}

// HasProperty reports whether r has the Unicode binary property name in ver.
func HasProperty(ver unicodeversion.Version, name string, r rune) bool {
	if len(name) > maxPropertyWordLen {
		return false
	}
	d := getVersionTables(ver)
	if s, ok := d.binaryProperties[name]; ok {
		return s.has(r)
	}
	if s, ok := lookupProperty(ver, name, ""); ok {
		return s.has(r)
	}
	return false
}

// HasCategory reports whether r belongs to the Unicode General_Category value name in ver.
func HasCategory(ver unicodeversion.Version, name string, r rune) bool {
	if len(name) > maxPropertyWordLen {
		return false
	}
	d := getVersionTables(ver)
	if s, ok := d.categories[name]; ok {
		return s.has(r)
	}
	if members, ok := majorCategories[name]; ok {
		//ekuma:bounded-loop checks at most 7 leaf general categories for a major category
		for _, m := range members {
			//ekuma:bounded-stdlib m is a 2-byte General_Category code from majorCategories
			if d.categories[m].has(r) {
				return true
			}
		}
		return false
	}
	if s, ok := lookupProperty(ver, "gc", name); ok {
		return s.has(r)
	}
	return false
}

// HasScript reports whether r belongs to the Unicode Script value name in ver.
func HasScript(ver unicodeversion.Version, name string, r rune) bool {
	if len(name) > maxPropertyWordLen {
		return false
	}
	d := getVersionTables(ver)
	if s, ok := d.scripts[name]; ok {
		return s.has(r)
	}
	if s, ok := lookupProperty(ver, "sc", name); ok {
		return s.has(r)
	}
	return false
}

// SimpleToUpper returns the simple uppercase mapping of r in ver, or r if none exists.
func SimpleToUpper(ver unicodeversion.Version, r rune) rune {
	if r < 0x80 {
		if 'a' <= r && r <= 'z' {
			return r - 'a' + 'A'
		}
		return r
	}
	if u, ok := getVersionTables(ver).simpleUpper[r]; ok {
		return u
	}
	return r
}

// isStringProperty reports whether name is a property of strings.
func isStringProperty(name string) bool {
	if len(name) > maxPropertyWordLen {
		return false
	}
	return stringPropertyNames[name]
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package displaynames provides the display names of Intl.DisplayNames.
package displaynames

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
)

// Names looks up the display names of a locale.
type Names struct {
	locale locale.CLDR
	// short reports whether the short forms are preferred.
	short bool
}

// New returns the names of the CLDR locale l, preferring the short forms when short is
// true.
func New(l locale.CLDR, short bool) Names {
	return Names{
		locale: l,
		short:  short,
	}
}

func (n Names) field(m cldr.Map, key string) (string, bool) {
	return locale.LookupField(m, n.locale, key)
}

// name returns the name key of LocaleDisplayNames, or its short form "|s" when n prefers
// short forms and there is one.
func (n Names) name(key string) (string, bool) {
	if n.short {
		//ekuma:bounded-alloc bounded BCP 47 display-name lookup key
		if v, ok := n.field(cldr.LocaleDisplayNames, key+"|s"); ok {
			return v, true
		}
	}
	return n.field(cldr.LocaleDisplayNames, key)
}

// Region returns the name of the region code in upper case.
func (n Names) Region(code string) (string, bool) {
	if n.short {
		//ekuma:bounded-alloc 2-3 byte BCP 47 region subtag
		if v, ok := n.field(cldr.LocaleDisplayNames, "r"+code); ok {
			return v, true
		}
	}
	return n.field(cldr.TerritoryNames, code)
}

// Script returns the name of the script code in title case.
func (n Names) Script(code string) (string, bool) {
	//ekuma:bounded-alloc 4-byte BCP 47 script subtag
	return n.name("s" + code)
}

// Calendar returns the name of the Unicode calendar type code.
func (n Names) Calendar(code string) (string, bool) {
	// The longest calendar name or alias in CLDR 49 is ethiopic-amete-alem.
	if len(code) > len("ethiopic-amete-alem") {
		return "", false
	}
	//ekuma:bounded-alloc validated calendar code <= 19 bytes
	return n.field(cldr.LocaleDisplayNames, "c"+locale.CanonicalizeUValue(poll.Bounded, "ca", code))
}

// Currency returns the name of the currency code in upper case.
func (n Names) Currency(code string) (string, bool) {
	//ekuma:bounded-alloc 3-byte ISO 4217 currency code
	return n.field(cldr.CurrencyData, code+"d")
}

// dateTimeFields maps the codes of date-time fields of ECMA-402 to the names of the fields of
// CLDR.
var dateTimeFields = map[string]string{
	"era":          "era",
	"year":         "year",
	"quarter":      "quarter",
	"month":        "month",
	"weekOfYear":   "week",
	"weekday":      "weekday",
	"day":          "day",
	"dayPeriod":    "dayperiod",
	"hour":         "hour",
	"minute":       "minute",
	"second":       "second",
	"timeZoneName": "zone",
}

// IsDateTimeField reports whether code is a code of a date-time field of ECMA-402.
func IsDateTimeField(code string) bool {
	if len(code) > 16 {
		return false
	}
	_, ok := dateTimeFields[code]
	return ok
}

// DateTimeField returns the name of the date-time field code in the style.
func (n Names) DateTimeField(code, style string) (string, bool) {
	if len(code) > 16 {
		return "", false
	}
	f := dateTimeFields[code]
	if style != "long" {
		//ekuma:bounded-alloc fixed ECMA-402 dateTimeField key and style ("short"/"narrow")
		if v, ok := n.field(cldr.DateFieldNames, f+"-"+style); ok {
			return v, true
		}
	}
	return n.field(cldr.DateFieldNames, f)
}

// CLDR 49 locales inherit these nested bracket replacements from root.
var nameBrackets = strings.NewReplacer("(", "[", ")", "]", "（", "［", "）", "］")

// Language returns the name of the canonical unicode_language_id id, with the names of
// dialects such as "American English" when dialect is true. An untranslated regular
// variant uses its subtag as its name. It reports false if a name is unavailable.
func (n Names) Language(poller poll.Poller, id locale.LanguageID, dialect bool) (string, bool) {
	hasScript, hasRegion := id.Script != "", id.Region != ""
	var name string
	found := false
	if dialect {
		lang := id.Language
		if hasScript && hasRegion {
			//ekuma:bounded-alloc BCP 47 language, script, and region subtags (<= 18 bytes)
			if name, found = n.name("l" + lang + "-" + id.Script + "-" + id.Region); found {
				hasScript, hasRegion = false, false
			}
		}
		if !found && hasScript {
			//ekuma:bounded-alloc BCP 47 language and script subtags (<= 14 bytes)
			if name, found = n.name("l" + lang + "-" + id.Script); found {
				hasScript = false
			}
		}
		if !found && hasRegion {
			//ekuma:bounded-alloc BCP 47 language and region subtags (<= 13 bytes)
			if name, found = n.name("l" + lang + "-" + id.Region); found {
				hasRegion = false
			}
		}
	}
	if !found {
		//ekuma:bounded-alloc BCP 47 language subtag (<= 8 bytes)
		v, ok := n.name("l" + id.Language)
		if !ok {
			return "", false
		}
		name = v
	}
	var qualifiers []string
	if hasScript {
		v, ok := n.Script(id.Script)
		if !ok {
			return "", false
		}
		qualifiers = append(qualifiers, nameBrackets.Replace(v))
	}
	if hasRegion {
		v, ok := n.Region(id.Region)
		if !ok {
			return "", false
		}
		qualifiers = append(qualifiers, nameBrackets.Replace(v))
	}
	//ekuma:bounded-loop canonical tags have unique variants and exit on first unknown variant, bounding iterations by fixed CLDR variant table
	for _, variant := range id.Variants {
		//ekuma:bounded-stdlib uppercases 2-3 char region subtag
		//ekuma:bounded-alloc BCP 47 variant subtag (<= 8 bytes)
		v, ok := n.field(cldr.LocaleDisplayNames, "v"+strings.ToUpper(variant))
		if !ok {
			if !cldr.RegularVariants.Contains(variant) {
				return "", false
			}
			v = variant
		}
		qualifiers = append(qualifiers, nameBrackets.Replace(v))
	}
	if len(qualifiers) == 0 {
		return name, true
	}
	pattern, _ := n.field(cldr.LocaleDisplayNames, "p")
	sep, _ := n.field(cldr.LocaleDisplayNames, "q")
	rest := joinQualifiers(poller, sep, qualifiers)
	return replacePair(poller, pattern, name, rest), true
}

// joinQualifiers folds qualifiers left-to-right using sep, matching repeated replacePair calls.
func joinQualifiers(poller poll.Poller, sep string, qualifiers []string) string {
	if len(qualifiers) == 1 {
		return qualifiers[0]
	}
	pos0, count0 := -1, 0
	pos1, count1 := -1, 0
	//ekuma:bounded-loop scans fixed CLDR locale separator pattern for {0}/{1}
	for i := 0; i+2 < len(sep); i++ {
		if sep[i] == '{' && sep[i+2] == '}' {
			switch sep[i+1] {
			case '0':
				pos0 = i
				count0++
				i += 2
			case '1':
				pos1 = i
				count1++
				i += 2
			}
		}
	}
	if count0 != 1 || count1 != 1 {
		rest := qualifiers[0]
		var pacer poll.Pacer
		for _, q := range qualifiers[1:] {
			pacer.Step(poller)
			rest = replacePair(poller, sep, rest, q)
		}
		pacer.Flush(poller)
		return rest
	}
	m := len(qualifiers) - 1
	total := len(qualifiers[0]) + m*(len(sep)-6)
	var pacer poll.Pacer
	for _, q := range qualifiers[1:] {
		pacer.Step(poller)
		total += len(q)
	}
	var b poll.StringBuilder
	b.Grow(poller, total)
	if pos0 < pos1 {
		pre, mid, suf := sep[:pos0], sep[pos0+3:pos1], sep[pos1+3:]
		if len(pre) > 0 {
			for range m {
				pacer.Step(poller)
				b.WriteString(poller, pre)
			}
		}
		b.WriteString(poller, qualifiers[0])
		for _, q := range qualifiers[1:] {
			pacer.Step(poller)
			b.WriteString(poller, mid)
			b.WriteString(poller, q)
			b.WriteString(poller, suf)
		}
	} else {
		pre, mid, suf := sep[:pos1], sep[pos1+3:pos0], sep[pos0+3:]
		for i := m; i >= 1; i-- {
			pacer.Step(poller)
			b.WriteString(poller, pre)
			b.WriteString(poller, qualifiers[i])
			b.WriteString(poller, mid)
		}
		b.WriteString(poller, qualifiers[0])
		if len(suf) > 0 {
			for range m {
				pacer.Step(poller)
				b.WriteString(poller, suf)
			}
		}
	}
	pacer.Flush(poller)
	return b.String()
}

// replacePair replaces "{0}" with a0 and "{1}" with a1 in pattern.
func replacePair(poller poll.Poller, pattern, a0, a1 string) string {
	var b poll.StringBuilder
	start := 0
	//ekuma:bounded-loop substitutes {0}/{1} in fixed CLDR locale display pattern
	for i := 0; i+2 < len(pattern); i++ {
		if pattern[i] == '{' && pattern[i+2] == '}' {
			var rep string
			switch pattern[i+1] {
			case '0':
				rep = a0
			case '1':
				rep = a1
			default:
				continue
			}
			if start == 0 {
				b.Grow(poller, len(pattern)+len(a0)+len(a1))
			}
			b.WriteString(poller, pattern[start:i])
			b.WriteString(poller, rep)
			i += 2
			start = i + 1
		}
	}
	if start == 0 {
		return pattern
	}
	b.WriteString(poller, pattern[start:])
	return b.String()
}

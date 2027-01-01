// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package locale

import (
	"slices"
	"strings"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/datetime"
	"github.com/hajimehoshi/ekuma/internal/localetag"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
)

// Calendars are the calendars that Intl supports, sorted.
var Calendars = []string{
	"buddhist",
	"chinese",
	"coptic",
	"dangi",
	"ethioaa",
	"ethiopic",
	"gregory",
	"hebrew",
	"indian",
	"islamic-civil",
	"islamic-tbla",
	"islamic-umalqura",
	"iso8601",
	"japanese",
	"persian",
	"roc",
}

func isSubdivisionSuffix(s string) bool {
	if len(s) < 1 || len(s) > 4 {
		return false
	}
	//ekuma:bounded-loop checks at most 4 bytes of a subdivision suffix
	for i := range len(s) {
		c := s[i]
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9') {
			return false
		}
	}
	return true
}

// regionOfSubdivision returns the canonical region of the Unicode subdivision value v of the
// keyword "rg" or "sd", and reports whether v is a valid unicode_subdivision_id.
func regionOfSubdivision(v string) (string, bool) {
	var reg, suffix string
	switch {
	case len(v) >= 3 && len(v) <= 6 && localetag.IsRegionSubtag(v[:2]):
		reg, suffix = strings.ToUpper(v[:2]), v[2:]
	case len(v) >= 4 && len(v) <= 7 && localetag.IsRegionSubtag(v[:3]):
		reg, suffix = v[:3], v[3:]
	default:
		return "", false
	}
	if !isSubdivisionSuffix(suffix) {
		return "", false
	}
	return canonicalizeLanguageID(poll.Bounded, LanguageID{Language: "und", Region: reg}).Region, true
}

// regionPreference implements RegionPreference of ECMA-402 for t, which is in canonical form. It
// returns the region of t and the region that its keyword "rg" overrides it with, which is empty
// when t has none.
func (t Tag) regionPreference() (region, override string) {
	if v, ok := t.Keyword("rg"); ok {
		if r, ok := regionOfSubdivision(v); ok {
			override = r
		}
	}
	if t.Region != "" {
		return t.Region, override
	}
	if v, ok := t.Keyword("sd"); ok {
		if r, ok := regionOfSubdivision(v); ok {
			return r, override
		}
	}
	if max, ok := AddLikelySubtags(t.LanguageID); ok && max.Region != "" {
		return max.Region, override
	}
	return "001", override
}

// EffectiveRegion returns the region whose regional preferences apply to t, which is in
// canonical form: the region override of [Tag.regionPreference] if any, or else the region.
func (t Tag) EffectiveRegion() string {
	region, override := t.regionPreference()
	if override != "" && worldContains(override) {
		return override
	}
	return region
}

// regionData returns the value of m for the regional preferences of the region region with the
// region override override, which may be empty. A region without a value of its own takes that
// of the world when the world contains it, and an override that the world does not contain
// gives way to the region.
func regionData(m cldr.Map, region, override string) string {
	if override != "" {
		if v, ok := m.Lookup(override); ok {
			return v
		}
		if worldContains(override) {
			v, _ := m.Lookup("001")
			return v
		}
	}
	if v, ok := m.Lookup(region); ok {
		return v
	}
	v, _ := m.Lookup("001")
	return v
}

// worldContains reports whether the territory containment of CLDR has the region r, in
// canonical case, in the world.
func worldContains(r string) bool {
	// The English names of regions cover the world and the placeholders.
	names, _ := cldr.TerritoryNames.Lookup("en")
	_, status := cldr.Field(names, r)
	return status == cldr.FieldPresent && !localetag.IsPlaceholderRegion(r)
}

// preferredCalendar returns the calendar identifier in canonical form for the calendar c of a
// CLDR calendar preference.
func preferredCalendar(c string) string {
	c = canonicalValue("ca", c)
	if c == "islamic" {
		return "islamic-civil"
	}
	return c
}

// CalendarsOf implements CalendarsOfLocale of ECMA-402 for t, which is in canonical form.
func CalendarsOf(t Tag) []string {
	if v, ok := t.Keyword("ca"); ok {
		return []string{v}
	}
	region, override := t.regionPreference()
	var cals []string
	//ekuma:bounded-loop iterates over fixed CLDR calendar preference list for a region
	//ekuma:bounded-stdlib iterates over fixed CLDR calendar preference list for a region
	for c := range strings.FieldsSeq(regionData(cldr.CalendarPreferences, region, override)) {
		c = preferredCalendar(c)
		//ekuma:bounded-stdlib slices.Contains over small CLDR calendar preference list
		if _, ok := slices.BinarySearch(Calendars, c); ok && !slices.Contains(cals, c) {
			cals = append(cals, c)
		}
	}
	return cals
}

// collationsOf returns the collation types of the CLDR locale l and its parents, other
// than "standard" and "search".
func collationsOf(poller poll.Poller, l CLDR) []string {
	var types []string
	var pacer poll.Pacer
	for {
		pacer.Steps(poller, localePollWeight)
		if v, ok := cldr.Collations.Lookup(string(l)); ok {
			//ekuma:bounded-loop inner loop iterates over fixed CLDR collation list for a locale; outer parent-chain loop polls
			//ekuma:bounded-stdlib v is a fixed CLDR collation list for a locale
			for c := range strings.FieldsSeq(v) {
				//ekuma:bounded-stdlib sorts small CLDR collation list (<= 16 items)
				if !slices.Contains(types, c) {
					types = poll.Append(poller, types, c)
				}
			}
		}
		p, ok := parent(l, true)
		if !ok {
			break
		}
		l = p
	}
	pacer.Flush(poller)
	//ekuma:bounded-stdlib sorts small CLDR collation list (<= 16 items)
	slices.Sort(types)
	return types
}

var maxCollationParentKeyLen = sync.OnceValue(func() int {
	n := maxAvailableLen()
	for i := range cldr.Collations.Len() {
		n = max(n, len(cldr.Collations.Key(i)))
	}
	for i := range cldr.CollationParentLocales.Len() {
		n = max(n, len(cldr.CollationParentLocales.Key(i)))
	}
	return n
})

// CollationsOf implements CollationsOfLocale of ECMA-402 for t, which is in canonical form,
// calling poller periodically for tags with many variants.
func CollationsOf(poller poll.Poller, t Tag) []string {
	if v, ok := t.Keyword("co"); ok {
		return []string{v}
	}
	if len(t.Variants) > 0 {
		maxLen := maxCollationParentKeyLen()
		base := t.LanguageID
		base.Variants = nil
		n := len(base.String(poller))
		keep := 0
		var pacer poll.Pacer
		for i, v := range t.Variants {
			pacer.Steps(poller, localePollWeight)
			if n+1+len(v) > maxLen {
				break
			}
			n += 1 + len(v)
			keep = i + 1
		}
		pacer.Flush(poller)
		t.Variants = t.Variants[:keep]
	}
	return collationsOf(poller, DataLocale(t.BaseName(poller)))
}

var allCollations = sync.OnceValue(func() []string {
	var types []string
	for i := range cldr.Collations.Len() {
		for c := range strings.FieldsSeq(cldr.Collations.Value(i)) {
			if !slices.Contains(types, c) {
				types = append(types, c)
			}
		}
	}
	slices.Sort(types)
	return types
})

// Collations returns a new slice containing the collation types of all locales, sorted.
func Collations() []string {
	//ekuma:bounded-stdlib clones small CLDR collation list
	return slices.Clone(allCollations())
}

// HourCyclesOf implements HourCyclesOfLocale of ECMA-402 for t, which is in canonical form.
func HourCyclesOf(t Tag) []string {
	if v, ok := t.Keyword("hc"); ok {
		return []string{v}
	}
	lang := t.Language
	if lang == "" || lang == "und" {
		if max, ok := AddLikelySubtags(t.LanguageID); ok {
			lang = max.Language
		}
	}
	region, override := t.regionPreference()
	var h string
	var ok bool
	if override != "" {
		h, ok = preferredHours(lang, override)
		if !ok && worldContains(override) {
			h, ok = cldr.PreferredHours.Lookup("001")
		}
	}
	if !ok {
		h, ok = preferredHours(lang, region)
	}
	if !ok {
		h, _ = cldr.PreferredHours.Lookup("001")
	}
	switch h {
	case "K":
		return []string{"h11"}
	case "h":
		return []string{"h12"}
	case "k":
		return []string{"h24"}
	}
	return []string{"h23"}
}

// preferredHours returns the preferred hour symbol of the language lang in the region r.
func preferredHours(lang, r string) (string, bool) {
	//ekuma:bounded-alloc BCP 47 language (<= 8 bytes) and region (<= 3 bytes) subtags
	if h, ok := cldr.PreferredHours.Lookup(lang + "-" + r); ok {
		return h, true
	}
	return cldr.PreferredHours.Lookup(r)
}

// NumberingSystemOf returns the default numbering system of the CLDR locale l.
func NumberingSystemOf(l CLDR) string {
	if v, ok := cldr.NumberingSystems.Lookup(string(l)); ok {
		//ekuma:bounded-stdlib v is a CLDR numberingSystems list
		first, _, _ := strings.Cut(v, " ")
		return first
	}
	return "latn"
}

// NumberingSystemsOf implements NumberingSystemsOfLocale of ECMA-402 for t, which is in
// canonical form, calling poller periodically for tags with many variants.
func NumberingSystemsOf(poller poll.Poller, t Tag) []string {
	if v, ok := t.Keyword("nu"); ok {
		return []string{v}
	}
	if l, ok := BestAvailableLocale(poller, t.BaseName(poller)); ok {
		if v, ok := cldr.NumberingSystems.Lookup(string(DataLocale(l))); ok {
			//ekuma:bounded-stdlib splits small CLDR numbering system list
			return strings.Split(v, " ")
		}
	}
	return []string{"latn"}
}

// NumberingSystems returns the numbering systems that have digits, sorted.
func NumberingSystems() []string {
	//ekuma:bounded-alloc copies static CLDR numbering system list
	out := make([]string, cldr.NumberingSystemDigits.Len())
	//ekuma:bounded-loop copies fixed CLDR numbering system table (~70 entries)
	for i := range out {
		out[i] = cldr.NumberingSystemDigits.Key(i)
	}
	return out
}

// TimeZonesOf implements TimeZonesOfLocale of ECMA-402 for t, which is in canonical form. It
// reports false when t has no region.
func TimeZonesOf(t Tag) ([]string, bool) {
	if t.Region == "" {
		return nil, false
	}
	zones := datetime.ZonesOfCountry(t.Region)
	//ekuma:bounded-stdlib zones is the bounded list of IANA zones for one country
	return slices.DeleteFunc(zones, func(id string) bool {
		_, primary, _, ok := datetime.LoadZone(id)
		//ekuma:bounded-stdlib primary and id are validated IANA zone IDs (<= 64 bytes)
		return !ok || primary != id
	}), true
}

// TextDirectionOf implements TextDirectionOfLocale of ECMA-402 for t, which is in canonical
// form. It returns "ltr", "rtl", or an empty string when the direction is unknown.
func TextDirectionOf(t Tag) string {
	script := t.Script
	if script == "" {
		if max, ok := AddLikelySubtags(t.LanguageID); ok {
			script = max.Script
		}
	}
	d, _ := cldr.ScriptDirections.Lookup(script)
	return d
}

// weekdays are the identifiers of the days of the week from Monday.
var weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// weekday returns the number of the day of the week with the identifier s, from 1 for Monday
// to 7 for Sunday, or 0 when s is not one.
func weekday(s string) int {
	return slices.Index(weekdays, s) + 1
}

// FirstDayOfWeek returns the first day of the week for t, from 1 for Monday to 7 for Sunday.
func FirstDayOfWeek(t Tag) int {
	region, override := t.regionPreference()
	return firstDayOfWeek(t, region, override)
}

func firstDayOfWeek(t Tag, region, override string) int {
	if v, ok := t.Keyword("fw"); ok {
		if d := weekday(v); d > 0 {
			return d
		}
	}
	return weekday(regionData(cldr.FirstDays, region, override))
}

// WeekInfoOf implements WeekInfoOfLocale of ECMA-402 for t, which is in canonical form. It
// returns the first day of the week and the days of the weekend, sorted, numbered from 1 for
// Monday to 7 for Sunday.
func WeekInfoOf(t Tag) (firstDay int, weekend []int) {
	region, override := t.regionPreference()
	firstDay = firstDayOfWeek(t, region, override)
	start := weekday(regionData(cldr.WeekendStarts, region, override))
	end := weekday(regionData(cldr.WeekendEnds, region, override))
	//ekuma:bounded-loop at most 7 iterations for days of the week
	for d := start; ; d = d%7 + 1 {
		weekend = append(weekend, d)
		if d == end || len(weekend) == 7 {
			break
		}
	}
	//ekuma:bounded-stdlib sorts <= 7 weekday entries
	slices.Sort(weekend)
	return firstDay, weekend
}

var allTimeZones = sync.OnceValue(func() []string {
	var zones []string
	for _, z := range datetime.PrimaryZones() {
		if _, primary, _, ok := datetime.LoadZone(z); ok {
			zones = append(zones, primary)
		}
	}
	slices.Sort(zones)
	return slices.Compact(zones)
})

// TimeZones returns a new slice containing the primary identifiers of the available time
// zones, sorted.
func TimeZones() []string {
	//ekuma:bounded-stdlib clones fixed IANA time zone list
	return slices.Clone(allTimeZones())
}

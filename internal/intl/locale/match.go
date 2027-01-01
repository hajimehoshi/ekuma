// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package locale

import (
	"strings"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
)

// defaultRegionLocales maps ECMA-402 derived available locales that are not listed
// directly in cldr.AvailableLocales to their CLDR data locale:
//   - the language-region form of each available language-script-region locale,
//     preferring the likely script of the language and region when available;
//   - every non-empty prefix of an available locale.
var defaultRegionLocales = sync.OnceValue(func() map[string]string {
	m := map[string]string{}
	var fallbackRegion map[string]string
	for i := range cldr.AvailableLocales.Len() {
		name := cldr.AvailableLocales.At(i)
		t, ok := Parse(poll.Bounded, name)
		if !ok {
			continue
		}
		if t.Script != "" && t.Region != "" && len(t.Variants) == 0 {
			short := LanguageID{
				Language: t.Language,
				Region:   t.Region,
			}
			shortKey := short.String(poll.Bounded)
			if !cldr.AvailableLocales.Contains(shortKey) {
				if max, ok := AddLikelySubtags(short); ok && max.Script == t.Script {
					m[shortKey] = name
				} else {
					if fallbackRegion == nil {
						fallbackRegion = map[string]string{}
					}
					if _, exists := fallbackRegion[shortKey]; !exists {
						fallbackRegion[shortKey] = name
					}
				}
			}
		}
		// Prefix closure: every non-empty prefix of an available locale is also available.
		for p := name; ; {
			pos := strings.LastIndexByte(p, '-')
			if pos < 0 {
				break
			}
			if pos >= 2 && p[pos-2] == '-' {
				pos -= 2
			}
			p = p[:pos]
			if !cldr.AvailableLocales.Contains(p) {
				if _, exists := m[p]; !exists {
					m[p] = name
				}
			}
		}
	}
	for k, v := range fallbackRegion {
		if _, exists := m[k]; !exists {
			m[k] = v
		}
	}
	return m
})

// maxAvailableLen is the length of the longest available locale.
var maxAvailableLen = sync.OnceValue(func() int {
	n := 0
	for i := range cldr.AvailableLocales.Len() {
		n = max(n, len(cldr.AvailableLocales.At(i)))
	}
	for s := range defaultRegionLocales() {
		n = max(n, len(s))
	}
	return n
})

// IsAvailable reports whether the canonical language tag s is an available locale.
func IsAvailable(s string) bool {
	if cldr.AvailableLocales.Contains(s) {
		return true
	}
	//ekuma:bounded-stdlib s is a BCP 47 language-script-region prefix (<= 16 bytes)
	_, ok := defaultRegionLocales()[s]
	return ok
}

// CLDR is a locale identifier resolved for CLDR table lookup, as returned by [DataLocale],
// [Parent], or [CollationParent].
type CLDR string

// DataLocale returns the locale of CLDR whose data applies to the available locale s.
func DataLocale(s string) CLDR {
	//ekuma:bounded-stdlib s is a BCP 47 language-script-region prefix (<= 16 bytes)
	if l, ok := defaultRegionLocales()[s]; ok && !cldr.AvailableLocales.Contains(s) {
		return CLDR(l)
	}
	return CLDR(s)
}

// Parent returns the parent locale of the CLDR locale l in the inheritance chain of CLDR,
// with "und" for the root locale, and reports false when l is the root locale.
func Parent(l CLDR) (CLDR, bool) {
	return parent(l, false)
}

// CollationParent returns the parent locale of the CLDR locale l in the inheritance chain
// of the collation data of CLDR, with "und" for the root locale, and reports false when l is
// the root locale.
func CollationParent(l CLDR) (CLDR, bool) {
	return parent(l, true)
}

// BestAvailableLocale implements BestAvailableLocale of ECMA-402 for the canonical language
// tag s and the available locales, calling poller periodically for long tags.
func BestAvailableLocale(poller poll.Poller, s string) (string, bool) {
	return allLocales.bestAvailableLocale(poller, s)
}

// matcher selects from an ordered set of available locales. Its zero value uses all available locales.
type matcher struct {
	available map[string]bool
	likely    likelyIndex
}

var allLocales matcher

// NewMatcher returns a matcher for an ordered subset of the available canonical locale identifiers.
func NewMatcher(supported []string) matcher {
	m := matcher{
		//ekuma:bounded-alloc builds matcher over static CLDR locale list at init
		available: make(map[string]bool, len(supported)),
		likely:    likelyIndex{},
	}
	//ekuma:bounded-loop test-only constructor indexing an ordered subset of available CLDR locale identifiers
	for _, name := range supported {
		//ekuma:bounded-stdlib name is a CLDR supported locale ID (<= 16 bytes)
		m.available[name] = true
		m.likely.add(name)
	}
	return m
}

func (m matcher) contains(s string) bool {
	if m.available != nil {
		if len(s) > 64 {
			return false
		}
		return m.available[s]
	}
	return len(s) <= maxAvailableLen() && IsAvailable(s)
}

// localePollWeight advances a [poll.Pacer] so loops poll every 1 << 10 steps.
const localePollWeight = poll.Interval / (1 << 10)

func (m matcher) bestAvailableLocale(poller poll.Poller, s string) (string, bool) {
	var pacer poll.Pacer
	for {
		pacer.Steps(poller, localePollWeight)
		if m.contains(s) {
			pacer.Flush(poller)
			//ekuma:bounded-stdlib m.contains(s) guarantees len(s) <= maxAvailableLen() or <= 64
			return strings.Clone(s), true
		}
		//ekuma:bounded-stdlib canonical BCP 47 tag subtags are bounded and the loop paces via pacer.Steps
		pos := strings.LastIndexByte(s, '-')
		if pos < 0 {
			pacer.Flush(poller)
			return "", false
		}
		if pos >= 2 && s[pos-2] == '-' {
			pos -= 2
		}
		s = s[:pos]
	}
}

type scriptRegion struct {
	script, region string
}

func (have scriptRegion) distance(want LanguageID, language string) int {
	//ekuma:bounded-stdlib BCP 47 language subtags are <= 8 bytes
	if want.Language != language {
		//ekuma:bounded-stdlib BCP 47 script subtags are 4 bytes
		if want.Script != have.script {
			return cldr.DefaultScriptDistance
		}
		// Cross-language rules have no language-specific regional preference.
		return cldr.RegionDistance("", "", want.Region, have.region)
	}
	//ekuma:bounded-stdlib BCP 47 script subtags are 4 bytes
	if want.Script == have.script {
		return cldr.RegionDistance(language, want.Script, want.Region, have.region)
	}
	distance := cldr.ScriptDistance(language, want.Script, have.script)
	if distance >= cldr.DefaultScriptDistance {
		return distance
	}
	return distance + cldr.RegionDistance(language, "", want.Region, have.region)
}

// For equivalent maximized locales, agreement on an explicit script takes
// precedence over agreement on an explicit region.
type subtagMask uint8

const (
	explicitRegion subtagMask = 1 << iota
	explicitScript
)

func explicitSubtags(id LanguageID) subtagMask {
	var mask subtagMask
	if id.HasExplicitScript() {
		mask |= explicitScript
	}
	if id.HasExplicitRegion() {
		mask |= explicitRegion
	}
	return mask
}

type localeForm struct {
	name     string
	explicit subtagMask
}

type regionalLocale struct {
	name string
	scriptRegion
	paradigm, likelyRegion bool
}

func newRegionalLocale(name string, id LanguageID) regionalLocale {
	likely, ok := AddLikelySubtags(LanguageID{
		Language: id.Language,
		Script:   id.Script,
	})
	//ekuma:bounded-stdlib id is a BCP 47 LanguageID (<= 32 bytes) and region subtags are 2-3 bytes
	return regionalLocale{
		name:         name,
		script:       id.Script,
		region:       id.Region,
		paradigm:     paradigmLocales()[id.String(poll.Bounded)],
		likelyRegion: ok && id.Region == likely.Region,
	}
}

func (c regionalLocale) preferredTo(other regionalLocale) bool {
	if c.paradigm != other.paradigm {
		return c.paradigm
	}
	//ekuma:bounded-stdlib BCP 47 script subtags are 4 bytes
	return c.script == other.script && c.likelyRegion && !other.likelyRegion
}

type languageLocales struct {
	forms   map[scriptRegion][]localeForm
	ordered []regionalLocale
}

type likelyIndex map[string]*languageLocales

var paradigmLocales = sync.OnceValue(func() map[string]bool {
	locales := map[string]bool{}
	for i := range cldr.ParadigmLocales.Len() {
		t, ok := Parse(poll.Bounded, cldr.ParadigmLocales.At(i))
		if !ok {
			continue
		}
		max, _ := AddLikelySubtags(t.LanguageID)
		locales[max.String(poll.Bounded)] = true
	}
	return locales
})

func (index likelyIndex) add(name string) {
	t, ok := Parse(poll.Bounded, name)
	if !ok || t.Language == "und" || len(t.Variants) != 0 {
		return
	}
	id, ok := AddLikelySubtags(t.LanguageID)
	if !ok {
		return
	}
	//ekuma:bounded-stdlib BCP 47 language subtags are <= 8 bytes
	locales := index[id.Language]
	if locales == nil {
		locales = &languageLocales{
			forms: map[scriptRegion][]localeForm{},
		}
		//ekuma:bounded-stdlib BCP 47 language subtags are <= 8 bytes
		index[id.Language] = locales
	}
	key := scriptRegion{
		script: id.Script,
		region: id.Region,
	}
	if len(locales.forms[key]) == 0 {
		locales.ordered = append(locales.ordered, newRegionalLocale(name, id))
	}
	locales.forms[key] = append(locales.forms[key], localeForm{
		name:     name,
		explicit: explicitSubtags(t.LanguageID),
	})
}

var likelyLocales = sync.OnceValue(func() likelyIndex {
	index := likelyIndex{}
	for i := range cldr.AvailableLocales.Len() {
		index.add(cldr.AvailableLocales.At(i))
	}
	return index
})

// exactForm selects among supported spellings of the same maximized identifier.
// prefix is an equivalent lookup match when one exists.
func (locales *languageLocales) exactForm(want LanguageID, language string, explicit subtagMask, prefix localeForm) string {
	if locales == nil {
		return prefix.name
	}
	best := prefix
	forms := locales.forms[scriptRegion{
		script: want.Script,
		region: want.Region,
	}]
	//ekuma:bounded-loop scans supported CLDR spellings of a single (language, script, region) tuple
	for _, form := range forms {
		//ekuma:bounded-stdlib BCP 47 language subtags are <= 8 bytes
		if want.Language != language {
			return form.name
		}
		if best.name == "" || form.explicit^explicit < best.explicit^explicit {
			best = form
		}
	}
	return best.name
}

// matchLanguage ranks the supported locales of language by script and region distance.
func (index likelyIndex) matchLanguage(want LanguageID, explicit subtagMask, language, prefix string) (string, int) {
	//ekuma:bounded-stdlib BCP 47 language subtags are <= 8 bytes
	locales := index[language]
	var equivalentPrefix localeForm
	bestDistance := cldr.DefaultScriptDistance
	var best regionalLocale
	if prefix != "" {
		if p, ok := Parse(poll.Bounded, prefix); ok {
			have, ok := AddLikelySubtags(p.LanguageID)
			//ekuma:bounded-stdlib BCP 47 language subtags are <= 8 bytes
			if ok && have.Language == language {
				candidate := scriptRegion{
					script: have.Script,
					region: have.Region,
				}
				distance := candidate.distance(want, language)
				if distance == 0 {
					equivalentPrefix = localeForm{
						name:     prefix,
						explicit: explicitSubtags(p.LanguageID),
					}
				} else if distance < bestDistance {
					best = newRegionalLocale(prefix, have)
					bestDistance = distance
				}
			}
		}
	}
	if exact := locales.exactForm(want, language, explicit, equivalentPrefix); exact != "" {
		return exact, 0
	}
	if locales == nil {
		return best.name, bestDistance
	}
	//ekuma:bounded-loop scans fixed CLDR supported locales for a single language
	for _, candidate := range locales.ordered {
		distance := candidate.distance(want, language)
		if distance < bestDistance || distance == bestDistance && best.name != "" && candidate.preferredTo(best) {
			best = candidate
			bestDistance = distance
		}
	}
	return best.name, bestDistance
}

// matchingLocale returns the closest available locale and its distance, or an empty name if none matches.
func (m matcher) matchingLocale(poller poll.Poller, t Tag, bestFit bool) (string, int) {
	name := t.BaseName(poller)
	prefix, _ := m.bestAvailableLocale(poller, name)
	//ekuma:bounded-stdlib prefix and name are CLDR available locale IDs (<= 16 bytes)
	if !bestFit || prefix == name {
		return prefix, 0
	}
	lookup := prefix
	if t.Language == "und" {
		if !t.HasExplicitScript() && !t.HasExplicitRegion() {
			return prefix, 0
		}
		// Only the explicit script or region identifies a language here.
		prefix = ""
	}
	want, ok := AddLikelySubtags(t.LanguageID)
	if !ok && t.HasExplicitScript() {
		// Best-fit matching can use the script's likely region to find a related language.
		//ekuma:bounded-alloc 4-byte BCP 47 script subtag
		want, ok = lookupLikelySubtags(t.LanguageID, "und-"+t.Script)
	}
	if !ok {
		if prefix == "" && lookup != "" {
			return lookup, lookupDistance
		}
		return prefix, 0
	}
	index := m.likely
	if index == nil {
		index = likelyLocales()
	}
	explicit := explicitSubtags(t.LanguageID)
	best, bestDistance := index.matchLanguage(want, explicit, want.Language, prefix)
	if bestDistance == 0 {
		return best, bestDistance
	}
	//ekuma:bounded-loop scans fixed CLDR related-languages distance list for one language
	for lang, languageDistance := range cldr.RelatedLanguages(want.Language) {
		if languageDistance >= bestDistance {
			break
		}
		l, distance := index.matchLanguage(want, explicit, lang, "")
		distance += languageDistance
		if l != "" && distance < bestDistance {
			best, bestDistance = l, distance
		}
	}
	if best == "" && lookup != "" {
		return lookup, lookupDistance
	}
	return best, bestDistance
}

// lookupDistance is the distance of a lookup match that best-fit matching rejects.
// ECMA-402 expects a best-fit result to be at least as good as the lookup result,
// so such a match stays acceptable, as the farthest one.
const lookupDistance = cldr.DefaultScriptDistance - 1

// ICU uses the distance between US and British English as the cost of moving
// one position down the requested locale list.
var requestDemotion = cldr.RegionDistance("en", "Latn", "US", "GB")

// Match returns the selected locale and corresponding canonical request, calling poller
// periodically over long lists or tags.
func (m matcher) Match(poller poll.Poller, requested []string, defaultLocale string, bestFit bool) (string, Tag) {
	var best string
	var request Tag
	remainingDistance := cldr.DefaultScriptDistance
	var pacer poll.Pacer
	for _, r := range requested {
		pacer.Steps(poller, localePollWeight)
		t, ok := Parse(poller, r)
		if !ok {
			continue
		}
		l, distance := m.matchingLocale(poller, t, bestFit)
		if l != "" && distance < remainingDistance {
			best, request = l, t
			remainingDistance = distance
		}
		// Every request remains eligible until the first match. After that,
		// each list position reduces the distance a later match may have.
		if best == "" {
			continue
		}
		remainingDistance -= requestDemotion
		if remainingDistance <= 0 {
			break
		}
	}
	pacer.Flush(poller)
	if best != "" {
		return best, request
	}
	t, ok := Parse(poller, defaultLocale)
	if !ok {
		return defaultLocale, Tag{Language: "und"}
	}
	return defaultLocale, t
}

// SupportedLocales returns the canonical requested tags that have an available match,
// calling poller periodically over long lists or tags.
func SupportedLocales(poller poll.Poller, requested []string, bestFit bool) []string {
	var out []string
	var pacer poll.Pacer
	for _, r := range requested {
		pacer.Steps(poller, localePollWeight)
		t, ok := Parse(poller, r)
		if !ok {
			continue
		}
		if l, _ := allLocales.matchingLocale(poller, t, bestFit); l != "" {
			out = poll.Append(poller, out, r)
		}
	}
	pacer.Flush(poller)
	return out
}

// Default returns the default locale: the available locale that best matches the locale of
// the host environment, or "en-US".
var Default = sync.OnceValue(func() string {
	if s, ok := fromHost(hostLocale()); ok {
		return s
	}
	return "en-US"
})

// fromHost returns the available locale that best matches the host locale s, which may be a
// POSIX locale name such as "ja_JP.UTF-8" or a comma- or colon-separated list of locales.
func fromHost(s string) (string, bool) {
	s = strings.TrimLeft(s, ",: \t\r\n")
	if i := strings.IndexAny(s, ",:"); i >= 0 {
		s = s[:i]
	}
	first := strings.TrimSpace(s)
	if first == "" || len(first) > 256 {
		return "", false
	}
	base, modifier, _ := strings.Cut(first, "@")
	base, _, _ = strings.Cut(base, ".")
	base = strings.ReplaceAll(base, "_", "-")
	if base == "" || base == "C" || base == "POSIX" {
		return "", false
	}
	t, ok := Parse(poll.Noop{}, base)
	if !ok {
		return "", false
	}
	if t.LanguageID.Script == "" {
		switch strings.ToLower(modifier) {
		case "latin":
			t.LanguageID.Script = "Latn"
		case "cyrillic":
			t.LanguageID.Script = "Cyrl"
		}
	}
	return BestAvailableLocale(poll.Noop{}, t.Canonicalize(poll.Noop{}).WithoutUnicode().String(poll.Noop{}))
}

// parent returns the parent locale of the CLDR locale l in the inheritance chain of CLDR,
// with "und" for the root locale, and reports false when l is the root locale.
// collation selects the parents of collation data, where, as in ICU, a locale whose script
// is not the likely one inherits from its language.
func parent(l CLDR, collation bool) (CLDR, bool) {
	s := string(l)
	if s == "und" {
		return "", false
	}
	if collation {
		if p, ok := cldr.CollationParentLocales.Lookup(s); ok {
			return CLDR(p), true
		}
		if s == "nb" || s == "nn" {
			return "no", true
		}
	} else if p, ok := cldr.ParentLocales.Lookup(s); ok {
		return CLDR(p), true
	}
	t, ok := Parse(poll.Bounded, s)
	if !ok {
		return "und", true
	}
	id := t.LanguageID
	switch {
	case len(id.Variants) > 0:
		id.Variants = id.Variants[:len(id.Variants)-1]
	case id.Region != "":
		id.Region = ""
	case id.Script != "" && collation:
		id.Script = ""
	case id.Script != "":
		// A script that is not the likely script of the language starts its own tree.
		if max, ok := AddLikelySubtags(LanguageID{
			Language: id.Language,
			//ekuma:bounded-stdlib BCP 47 script subtags are 4 bytes
		}); !ok || max.Script != id.Script {
			return "und", true
		}
		id.Script = ""
	default:
		return "und", true
	}
	return CLDR(id.String(poll.Bounded)), true
}

// LookupField returns the field key of the records in m for the CLDR locale l, inheriting
// the field from its ancestors.
func LookupField(m cldr.Map, l CLDR, key string) (string, bool) {
	//ekuma:bounded-loop walks resolved CLDR locale parent chain (at most ~4 steps)
	for ok := true; ok; l, ok = Parent(l) {
		r, ok := m.Lookup(string(l))
		if !ok {
			continue
		}
		switch v, st := cldr.Field(r, key); st {
		case cldr.FieldPresent:
			return v, true
		case cldr.FieldBlocked:
			return "", false
		}
	}
	return "", false
}

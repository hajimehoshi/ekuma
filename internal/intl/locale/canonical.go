// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package locale

import (
	"cmp"
	"slices"
	"strings"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/localetag"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
)

// maxAliasSteps bounds the alias replacements of a unicode_language_id. The CLDR aliases
// settle in a few steps; the bound guards against a cycle in the data.
const maxAliasSteps = 16

// parseReplacement parses the replacement of an alias rule, ignoring a private use part.
func parseReplacement(s string) LanguageID {
	s, _, _ = strings.Cut(s, "-x-")
	t, ok := Parse(nil, s)
	if !ok {
		return LanguageID{}
	}
	return t.LanguageID
}

// applyAlias replaces the fields of id that the alias rule with the type rule matches by the
// fields of repl. The other fields of repl fill the fields of id that are empty.
func applyAlias(poller poll.Poller, id *LanguageID, rule, repl LanguageID) {
	if rule.Language != "und" || id.Language == "und" {
		id.Language = repl.Language
	}
	if rule.Script != "" || id.Script == "" {
		id.Script = repl.Script
	}
	if rule.Region != "" || id.Region == "" {
		id.Region = repl.Region
	}
	vs := filterVariantsPolled(poller, id.Variants, rule.Variants)
	origLen := len(vs)
	for _, v := range repl.Variants {
		if _, found := slices.BinarySearch(vs[:origLen], v); !found && !slices.Contains(vs[origLen:], v) {
			vs = append(vs, v)
		}
	}
	if len(vs) != origLen {
		sortPolled(poller, vs)
	}
	id.Variants = vs
}

// aliasSubtags returns the set of the subtags after the language of the keys of the
// language alias rules.
var aliasSubtags = sync.OnceValue(func() map[string]struct{} {
	m := map[string]struct{}{}
	for i := range cldr.LanguageAliases.Len() {
		_, rest, _ := strings.Cut(cldr.LanguageAliases.Key(i), "-")
		for t := range strings.SplitSeq(rest, "-") {
			if t != "" {
				m[t] = struct{}{}
			}
		}
	}
	return m
})

// replaceLanguageAlias applies the rule for key to id and reports whether it exists.
func replaceLanguageAlias(poller poll.Poller, id *LanguageID, key string) bool {
	r, ok := cldr.LanguageAliases.Lookup(key)
	if !ok {
		return false
	}
	applyAlias(poller, id, parseReplacement(key), parseReplacement(r))
	return true
}

// replaceCompoundAlias applies the first matching compound language alias in CLDR 49.
func replaceCompoundAlias(poller poll.Poller, id *LanguageID) bool {
	// Each compound rule has two subtags. UTS 35 gives a language and region
	// precedence over a language and variant, then a pair of variants.
	// An "und" in a rule matches any language and does not count as a subtag.
	if id.Region != "" && replaceLanguageAlias(poller, id, id.Language+"-"+id.Region) {
		return true
	}
	aliased := aliasSubtags()
	var variants []string
	for i, v := range id.Variants {
		if poller != nil && i&(sortChunk-1) == sortChunk-1 {
			poller.Poll()
		}
		if _, ok := aliased[v]; ok {
			if id.Language != "und" && replaceLanguageAlias(poller, id, id.Language+"-"+v) {
				return true
			}
			variants = append(variants, v)
		}
	}
	for i, v := range variants {
		for j, w := range variants[i+1:] {
			if poller != nil && j&(sortChunk-1) == sortChunk-1 {
				poller.Poll()
			}
			if replaceLanguageAlias(poller, id, "und-"+v+"-"+w) {
				return true
			}
		}
	}
	return false
}

// replaceAliases replaces the aliases in id as the canonicalization of UTS 35 does.
func replaceAliases(poller poll.Poller, id *LanguageID) {
	for range maxAliasSteps {
		if replaceCompoundAlias(poller, id) || replaceLanguageAlias(poller, id, id.Language) {
			continue
		}
		if id.Script != "" {
			if r, ok := cldr.ScriptAliases.Lookup(id.Script); ok {
				id.Script = r
				continue
			}
		}
		if id.Region != "" {
			if r, ok := cldr.TerritoryAliases.Lookup(id.Region); ok {
				id.Region = replacementRegion(*id, strings.Fields(r))
				continue
			}
		}
		changed := false
		for i, v := range id.Variants {
			if poller != nil && i&(sortChunk-1) == sortChunk-1 {
				poller.Poll()
			}
			if replaceLanguageAlias(poller, id, "und-"+v) {
				changed = true
				break
			}
			if r, ok := cldr.VariantAliases.Lookup(v); ok {
				for j := i; j+1 < len(id.Variants); j += sortChunk {
					if poller != nil && j > i {
						poller.Poll()
					}
					end := min(j+sortChunk, len(id.Variants)-1)
					copy(id.Variants[j:end], id.Variants[j+1:end+1])
				}
				id.Variants[len(id.Variants)-1] = ""
				vs := id.Variants[:len(id.Variants)-1]
				if _, found := slices.BinarySearch(vs, r); !found {
					vs = append(vs, r)
					sortPolled(poller, vs)
				}
				id.Variants = vs
				changed = true
				break
			}
		}
		if !changed {
			return
		}
	}
}

// replacementRegion returns the region among regions, the replacements of a region alias,
// that the language and script of id are most likely used in, or the first one.
func replacementRegion(id LanguageID, regions []string) string {
	if len(regions) > 1 {
		max, ok := AddLikelySubtags(LanguageID{
			Language: id.Language,
			Script:   id.Script,
		})
		if ok && slices.Contains(regions, max.Region) {
			return max.Region
		}
	}
	return regions[0]
}

// canonicalizeLanguageID returns id in canonical form, with sorted variants and the aliases replaced.
func canonicalizeLanguageID(poller poll.Poller, id LanguageID) LanguageID {
	id.Variants = cloneStringsPolled(poller, id.Variants)
	sortPolled(poller, id.Variants)
	replaceAliases(poller, &id)
	return id
}

// canonicalValue returns the canonical value of the keyword key with the value v.
func canonicalValue(key, v string) string {
	if r, ok := cldr.KeywordAliases.Lookup(key + "-" + v); ok {
		v = r
	}
	switch key {
	case "rg", "sd":
		if r, ok := cldr.SubdivisionAliases.Lookup(v); ok {
			v, _, _ = strings.Cut(r, " ")
			if len(v) == 2 || len(v) == 3 {
				v = strings.ToLower(v) + "zzzz"
			}
		}
	}
	return v
}

// Canonicalize returns t in the canonical form of ECMA-402's CanonicalizeUnicodeLocaleId,
// calling poll periodically for a tag of many subtags.
func (t Tag) Canonicalize(poller poll.Poller) Tag {
	t.LanguageID = canonicalizeLanguageID(poller, t.LanguageID)

	attrs := cloneStringsPolled(poller, t.Attributes)
	sortPolled(poller, attrs)
	t.Attributes = compactPolled(poller, attrs)
	var kws []Keyword
	var keys []string
	var seen map[string]struct{}
	for i, k := range t.Keywords {
		if poller != nil && i&(sortChunk-1) == sortChunk-1 {
			poller.Poll()
		}
		if localetag.HasDuplicate(&seen, keys, k.Key) {
			continue
		}
		keys = append(keys, k.Key)
		k.Value = canonicalValue(k.Key, k.Value)
		if k.Value == "true" {
			k.Value = ""
		}
		kws = append(kws, k)
	}
	sortKeywordsPolled(poller, kws)
	t.Keywords = kws

	if t.TLang.Language != "" {
		t.TLang = canonicalizeLanguageID(poller, t.TLang)
	}
	var tfs []Keyword
	keys, seen = keys[:0], nil
	for i, k := range t.TFields {
		if poller != nil && i&(sortChunk-1) == sortChunk-1 {
			poller.Poll()
		}
		if localetag.HasDuplicate(&seen, keys, k.Key) {
			continue
		}
		keys = append(keys, k.Key)
		k.Value = canonicalValue(k.Key, k.Value)
		tfs = append(tfs, k)
	}
	sortKeywordsPolled(poller, tfs)
	t.TFields = tfs

	t.Others = slices.Clone(t.Others)
	sortPolled(poller, t.Others)
	return t
}

// Canonicalize returns the canonical form of the language tag s, and reports whether s is a
// structurally valid language tag. poll, which may be nil, is called now and then for a tag
// of many subtags, and may stop the canonicalization by panicking.
func Canonicalize(poller poll.Poller, s string) (string, bool) {
	t, ok := Parse(poller, s)
	if !ok {
		return "", false
	}
	return t.Canonicalize(poller).String(poller), true
}

// filterVariantsPolled returns a slice containing the elements of vs not in remove, preserving
// order and polling periodically on long slices.
func filterVariantsPolled(poller poll.Poller, vs, remove []string) []string {
	if len(remove) == 0 {
		return vs
	}
	var out int
	for i, v := range vs {
		if poller != nil && i&(sortChunk-1) == sortChunk-1 {
			poller.Poll()
		}
		if !slices.Contains(remove, v) {
			vs[out] = v
			out++
		}
	}
	return vs[:out]
}

// cloneStringsPolled copies s while polling periodically on long slices.
func cloneStringsPolled(poller poll.Poller, s []string) []string {
	if len(s) == 0 {
		return nil
	}
	if poller != nil && len(s) > sortChunk {
		poller.Poll()
	}
	out := make([]string, len(s))
	for i := 0; i < len(s); i += sortChunk {
		if poller != nil && i > 0 {
			poller.Poll()
		}
		end := min(i+sortChunk, len(s))
		copy(out[i:end], s[i:end])
	}
	return out
}

// compactPolled is slices.Compact with periodic polling for long slices.
func compactPolled(poller poll.Poller, s []string) []string {
	if poller == nil || len(s) <= sortChunk {
		return slices.Compact(s)
	}
	k := 1
	for i := 1; i < len(s); i++ {
		if i&(sortChunk-1) == sortChunk-1 {
			poller.Poll()
		}
		if s[i] != s[i-1] {
			s[k] = s[i]
			k++
		}
	}
	poll.Clear(poller, s[k:])
	return s[:k]
}

// sortKeywordsPolled sorts s by Key, calling poll periodically for long slices.
func sortKeywordsPolled(poller poll.Poller, s []Keyword) {
	cmpKey := func(a, b Keyword) int { return cmp.Compare(a.Key, b.Key) }
	if poller == nil || len(s) <= sortChunk {
		slices.SortFunc(s, cmpKey)
		return
	}
	for i := 0; i < len(s); i += sortChunk {
		poller.Poll()
		slices.SortFunc(s[i:min(i+sortChunk, len(s))], cmpKey)
	}
	src, dst := s, make([]Keyword, len(s))
	var steps int
	for w := sortChunk; w < len(s); w *= 2 {
		for lo := 0; lo < len(s); lo += 2 * w {
			mid, hi := min(lo+w, len(s)), min(lo+2*w, len(s))
			i, j := lo, mid
			for k := lo; k < hi; k++ {
				if steps++; steps == sortChunk {
					steps = 0
					poller.Poll()
				}
				if j >= hi || i < mid && src[i].Key <= src[j].Key {
					dst[k] = src[i]
					i++
				} else {
					dst[k] = src[j]
					j++
				}
			}
		}
		src, dst = dst, src
	}
	poll.Copy(poller, s, src)
}

// sortChunk is the number of strings that sortPolled sorts or merges between two calls of its
// poll function.
const sortChunk = 1 << 14

// sortPolled sorts s, calling poll, which may be nil, now and then for a long s.
func sortPolled(poller poll.Poller, s []string) {
	if poller == nil || len(s) <= sortChunk {
		slices.Sort(s)
		return
	}
	for i := 0; i < len(s); i += sortChunk {
		poller.Poll()
		slices.Sort(s[i:min(i+sortChunk, len(s))])
	}
	// The sorted runs of width w are merged in pairs from src into dst.
	src, dst := s, make([]string, len(s))
	var steps int
	for w := sortChunk; w < len(s); w *= 2 {
		for lo := 0; lo < len(s); lo += 2 * w {
			mid, hi := min(lo+w, len(s)), min(lo+2*w, len(s))
			i, j := lo, mid
			for k := lo; k < hi; k++ {
				if steps++; steps == sortChunk {
					steps = 0
					poller.Poll()
				}
				if j >= hi || i < mid && src[i] <= src[j] {
					dst[k] = src[i]
					i++
				} else {
					dst[k] = src[j]
					j++
				}
			}
		}
		src, dst = dst, src
	}
	poll.Copy(poller, s, src)
}

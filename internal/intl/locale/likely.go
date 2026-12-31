// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package locale

import (
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
)

// AddLikelySubtags implements the Add Likely Subtags algorithm of UTS 35 for id, which is in
// canonical form. It reports false when the likely subtags of id are unknown.
func AddLikelySubtags(id LanguageID) (LanguageID, bool) {
	l, s, r := id.Language, id.Script, id.Region
	if !id.HasExplicitScript() {
		s = ""
	}
	if !id.HasExplicitRegion() {
		r = ""
	}
	var keys []string
	if s != "" && r != "" {
		// A fully specified language ID needs no entry in the likely-subtags data.
		if l != "und" {
			return id, true
		}
		//ekuma:bounded-alloc BCP 47 language, script, and region subtags (<= 17 bytes)
		keys = append(keys, l+"-"+s+"-"+r)
	}
	if s != "" {
		//ekuma:bounded-alloc BCP 47 language and script subtags (<= 13 bytes)
		keys = append(keys, l+"-"+s)
	}
	if r != "" {
		//ekuma:bounded-alloc BCP 47 language and region subtags (<= 12 bytes)
		keys = append(keys, l+"-"+r)
	}
	keys = append(keys, l)
	//ekuma:bounded-loop checks at most 4 likely-subtag lookup keys
	for _, k := range keys {
		if max, ok := lookupLikelySubtags(id, k); ok {
			return max, true
		}
	}
	return id, false
}

// lookupLikelySubtags fills the missing fields of id from the entry for key.
func lookupLikelySubtags(id LanguageID, key string) (LanguageID, bool) {
	v, ok := cldr.LikelySubtags.Lookup(key)
	if !ok {
		return id, false
	}
	t, ok := Parse(poll.Bounded, v)
	if !ok {
		return id, false
	}
	if id.Language == "und" {
		id.Language = t.Language
	}
	if !id.HasExplicitScript() {
		id.Script = t.Script
	}
	if !id.HasExplicitRegion() {
		id.Region = t.Region
	}
	return id, true
}

// RemoveLikelySubtags implements the Remove Likely Subtags algorithm of UTS 35 for id, which
// is in canonical form, favoring the region over the script. It reports false when the
// likely subtags of id are unknown.
func RemoveLikelySubtags(id LanguageID) (LanguageID, bool) {
	max, ok := AddLikelySubtags(LanguageID{
		Language: id.Language,
		Script:   id.Script,
		Region:   id.Region,
	})
	if !ok {
		return id, false
	}
	for _, trial := range []LanguageID{
		{
			Language: max.Language,
		},
		{
			Language: max.Language,
			Region:   max.Region,
		},
		{
			Language: max.Language,
			Script:   max.Script,
		},
	} {
		m, ok := AddLikelySubtags(trial)
		//ekuma:bounded-stdlib BCP 47 language/script/region subtags are <= 8 bytes each
		if ok && m.Language == max.Language && m.Script == max.Script && m.Region == max.Region {
			trial.Variants = id.Variants
			return trial, true
		}
	}
	max.Variants = id.Variants
	return max, true
}

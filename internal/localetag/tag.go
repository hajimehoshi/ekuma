// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package localetag parses Unicode BCP 47 locale identifiers.
package localetag

import (
	"slices"
	"strings"
)

// LanguageID is a unicode_language_id in canonical case: the language in lower case, the
// script in title case, the region in upper case and the variants in lower case.
type LanguageID struct {
	// Language is the language subtag, "und" for an undetermined language.
	Language string
	// Script is the script subtag, or empty.
	Script string
	// Region is the region subtag, or empty.
	Region string
	// Variants are the variant subtags.
	Variants []string
}

// HasExplicitScript reports whether id carries a concrete script subtag (not empty or "Zzzz").
func (id LanguageID) HasExplicitScript() bool {
	return id.Script != "" && id.Script != "Zzzz"
}

// HasExplicitRegion reports whether id carries a concrete region subtag (not empty or "ZZ").
func (id LanguageID) HasExplicitRegion() bool {
	return id.Region != "" && id.Region != "ZZ"
}

// IsUncontainedRegion reports whether the region subtag r, in canonical case, is the unknown
// region or a private use code, which no region contains.
func IsUncontainedRegion(r string) bool {
	if len(r) != 2 {
		return false
	}
	switch r[0] {
	case 'Q':
		return r[1] >= 'M'
	case 'X':
		// CLDR assigns XK to Kosovo.
		return r != "XK"
	}
	return r == "AA" || r == "ZZ"
}

// Keyword is a key of a Unicode locale extension with its value.
type Keyword struct {
	Key string
	// Value is the subtags of the value joined by "-", empty when there are none.
	Value string
}

// Tag is a Unicode BCP 47 locale identifier.
type Tag struct {
	LanguageID

	// Attributes are the attributes of the Unicode locale extension.
	Attributes []string
	// Keywords are the keywords of the Unicode locale extension.
	Keywords []Keyword
	// HasUnicode reports whether the tag has a Unicode locale extension.
	HasUnicode bool

	// TLang is the tlang of the transformed extension, with an empty Language when there
	// is none.
	TLang LanguageID
	// TFields are the tfields of the transformed extension.
	TFields []Keyword
	// HasTransformed reports whether the tag has a transformed extension.
	HasTransformed bool

	// Others are the other extensions, each with its singleton, in lower case.
	Others []string
	// PrivateUse is the private use extension with its singleton in lower case, or empty.
	PrivateUse string
}

func isAlpha(s string) bool {
	for i := range len(s) {
		c := s[i]
		if !('a' <= c && c <= 'z') {
			return false
		}
	}
	return true
}

func isDigit(s string) bool {
	for i := range len(s) {
		c := s[i]
		if !('0' <= c && c <= '9') {
			return false
		}
	}
	return true
}

func isAlphanum(s string) bool {
	for i := range len(s) {
		c := s[i]
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9') {
			return false
		}
	}
	return true
}

// pollStep is the number of subtags or items processed between poll calls.
const pollStep = 1 << 14

type pacer struct {
	poll  func()
	steps int
}

func (p *pacer) step(n int) {
	if p.poll == nil {
		return
	}
	p.steps += n
	if p.steps >= pollStep {
		p.steps = 0
		p.poll()
	}
}

// lower returns s in ASCII lower case.
func lower(s string) string {
	for i := range len(s) {
		if c := s[i]; 'A' <= c && c <= 'Z' {
			return strings.ToLower(s)
		}
	}
	return s
}

// lowerPolled returns s in ASCII lower case, polling p periodically for long strings.
func lowerPolled(s string, p *pacer) string {
	firstUpper := -1
	for i := 0; i < len(s); {
		end := min(i+pollStep, len(s))
		for j := i; j < end; j++ {
			if c := s[j]; 'A' <= c && c <= 'Z' {
				firstUpper = j
				break
			}
		}
		if firstUpper >= 0 {
			break
		}
		p.step(end - i)
		i = end
	}
	if firstUpper < 0 {
		return s
	}
	if len(s) <= pollStep || p.poll == nil {
		buf := make([]byte, len(s))
		copy(buf[:firstUpper], s[:firstUpper])
		for j := firstUpper; j < len(s); j++ {
			c := s[j]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf[j] = c
		}
		return string(buf)
	}
	var b strings.Builder
	b.Grow(pollStep)
	for i := 0; i < firstUpper; i += pollStep {
		end := min(i+pollStep, firstUpper)
		b.WriteString(s[i:end])
		p.step(end - i)
	}
	var tmp [4096]byte
	for i := firstUpper; i < len(s); {
		end := min(i+pollStep, len(s))
		for pos := i; pos < end; {
			n := min(len(tmp), end-pos)
			for j := range n {
				c := s[pos+j]
				if 'A' <= c && c <= 'Z' {
					c += 'a' - 'A'
				}
				tmp[j] = c
			}
			b.Write(tmp[:n])
			pos += n
		}
		p.step(end - i)
		i = end
	}
	return b.String()
}

// IsLanguageSubtag reports whether s, in lower case, is a unicode_language_subtag.
func IsLanguageSubtag(s string) bool {
	return (len(s) >= 2 && len(s) <= 3 || len(s) >= 5 && len(s) <= 8) && isAlpha(s)
}

// IsScriptSubtag reports whether s, in lower case, is a unicode_script_subtag.
func IsScriptSubtag(s string) bool {
	return len(s) == 4 && isAlpha(s)
}

// IsRegionSubtag reports whether s, in lower case, is a unicode_region_subtag.
func IsRegionSubtag(s string) bool {
	return len(s) == 2 && isAlpha(s) || len(s) == 3 && isDigit(s)
}

// IsVariantSubtag reports whether s, in lower case, is a unicode_variant_subtag.
func IsVariantSubtag(s string) bool {
	return len(s) >= 5 && len(s) <= 8 && isAlphanum(s) || len(s) == 4 && isDigit(s[:1]) && isAlphanum(s)
}

// IsTypePolled reports whether s, in lower case, matches the type production of a Unicode locale
// identifier, calling poll periodically for long inputs.
func IsTypePolled(s string, poll func()) bool {
	if s == "" {
		return false
	}
	p := pacer{poll: poll}
	for start := 0; ; {
		p.step(1)
		end := start
		for end < len(s) && s[end] != '-' && end-start <= 8 {
			end++
		}
		t := s[start:end]
		if len(t) < 3 || len(t) > 8 || !isAlphanum(t) {
			return false
		}
		if end == len(s) {
			return true
		}
		start = end + 1
	}
}

func isKey(s string) bool {
	return len(s) == 2 && isAlphanum(s[:1]) && isAlpha(s[1:])
}

func isTKey(s string) bool {
	return len(s) == 2 && isAlpha(s[:1]) && isDigit(s[1:])
}

func title(s string) string {
	return strings.ToUpper(s[:1]) + s[1:]
}

type subtagScanner struct {
	s        string
	pos      int
	cur      string
	curStart int
	curEnd   int
	done     bool
	bad      bool
	p        pacer
}

func newSubtagScanner(s string, poll func()) subtagScanner {
	sc := subtagScanner{
		s: s,
		p: pacer{poll: poll},
	}
	sc.advance()
	return sc
}

func (sc *subtagScanner) advance() {
	if sc.pos > len(sc.s) {
		sc.done = true
		sc.cur = ""
		return
	}
	sc.p.step(1)
	start := sc.pos
	i := start
	hasUpper := false
	for i < len(sc.s) && sc.s[i] != '-' {
		c := sc.s[i]
		if c >= 0x80 || i-start >= 8 {
			sc.bad = true
			sc.done = true
			sc.cur = ""
			return
		}
		if 'A' <= c && c <= 'Z' {
			hasUpper = true
		}
		i++
	}
	if i == start {
		sc.bad = true
		sc.done = true
		sc.cur = ""
		return
	}
	sc.curStart = start
	sc.curEnd = i
	raw := sc.s[start:i]
	if hasUpper {
		var buf [8]byte
		for j := range len(raw) {
			c := raw[j]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf[j] = c
		}
		sc.cur = string(buf[:len(raw)])
	} else {
		sc.cur = raw
	}
	if i < len(sc.s) {
		sc.pos = i + 1
	} else {
		sc.pos = len(sc.s) + 1
	}
}

// parseLanguageID parses the unicode_language_id at the current position of sc. It reports false
// when the language subtag is missing or variants repeat.
func parseLanguageID(sc *subtagScanner) (LanguageID, bool) {
	var id LanguageID
	if sc.done || !IsLanguageSubtag(sc.cur) {
		return id, false
	}
	id.Language = sc.cur
	sc.advance()
	if !sc.done && IsScriptSubtag(sc.cur) {
		id.Script = title(sc.cur)
		sc.advance()
	}
	if !sc.done && IsRegionSubtag(sc.cur) {
		id.Region = strings.ToUpper(sc.cur)
		sc.advance()
	}
	var seen map[string]struct{}
	for !sc.done && IsVariantSubtag(sc.cur) {
		if HasDuplicate(&seen, id.Variants, sc.cur) {
			return id, false
		}
		id.Variants = append(id.Variants, sc.cur)
		sc.advance()
	}
	return id, !sc.bad
}

// Parse parses s as a structurally valid language tag in the sense of ECMA-402: a Unicode
// BCP 47 locale identifier without duplicate variants or singletons. It keeps the order of
// the subtags.
// ParsePolled parses a Unicode BCP 47 locale identifier, calling poll periodically for long inputs.
func ParsePolled(s string, poll func()) (Tag, bool) {
	var t Tag
	sc := newSubtagScanner(s, poll)
	if sc.bad || sc.done {
		return t, false
	}
	id, ok := parseLanguageID(&sc)
	if !ok {
		return t, false
	}
	t.LanguageID = id
	var singletons []byte
	for !sc.done {
		st := sc.cur
		extStart := sc.curStart
		if len(st) != 1 || !isAlphanum(st) {
			return t, false
		}
		if slices.Contains(singletons, st[0]) {
			return t, false
		}
		singletons = append(singletons, st[0])
		sc.advance()
		if sc.bad {
			return t, false
		}
		switch st[0] {
		case 'x':
			hasAny := false
			var end int
			for !sc.done && isAlphanum(sc.cur) {
				hasAny = true
				end = sc.curEnd
				sc.advance()
			}
			if sc.bad || !hasAny || !sc.done {
				return t, false
			}
			t.PrivateUse = lowerPolled(s[extStart:end], &sc.p)
		case 'u':
			t.HasUnicode = true
			hasAny := false
			for !sc.done && len(sc.cur) >= 3 && isAlphanum(sc.cur) {
				hasAny = true
				t.Attributes = append(t.Attributes, sc.cur)
				sc.advance()
			}
			for !sc.done && len(sc.cur) == 2 {
				if !isKey(sc.cur) {
					return t, false
				}
				hasAny = true
				k := Keyword{
					Key: sc.cur,
				}
				sc.advance()
				valStart := -1
				valEnd := 0
				for !sc.done && len(sc.cur) >= 3 && isAlphanum(sc.cur) {
					if valStart < 0 {
						valStart = sc.curStart
					}
					valEnd = sc.curEnd
					sc.advance()
				}
				if valStart >= 0 {
					k.Value = lowerPolled(s[valStart:valEnd], &sc.p)
				}
				t.Keywords = append(t.Keywords, k)
			}
			if sc.bad || !hasAny {
				return t, false
			}
		case 't':
			t.HasTransformed = true
			hasAny := false
			if !sc.done && IsLanguageSubtag(sc.cur) {
				tlang, ok := parseLanguageID(&sc)
				if !ok {
					return t, false
				}
				hasAny = true
				t.TLang = tlang
			}
			for !sc.done && isTKey(sc.cur) {
				hasAny = true
				k := Keyword{
					Key: sc.cur,
				}
				sc.advance()
				valStart := -1
				valEnd := 0
				for !sc.done && len(sc.cur) >= 3 && isAlphanum(sc.cur) {
					if valStart < 0 {
						valStart = sc.curStart
					}
					valEnd = sc.curEnd
					sc.advance()
				}
				if sc.bad || valStart < 0 {
					return t, false
				}
				k.Value = lowerPolled(s[valStart:valEnd], &sc.p)
				t.TFields = append(t.TFields, k)
			}
			if sc.bad || !hasAny {
				return t, false
			}
		default:
			hasAny := false
			var end int
			for !sc.done && len(sc.cur) >= 2 && isAlphanum(sc.cur) {
				hasAny = true
				end = sc.curEnd
				sc.advance()
			}
			if sc.bad || !hasAny {
				return t, false
			}
			t.Others = append(t.Others, lowerPolled(s[extStart:end], &sc.p))
		}
	}
	if sc.bad {
		return t, false
	}
	return t, true
}

// StringPolled returns id as a language tag, calling poll periodically for long variant lists.
func (id LanguageID) StringPolled(poll func()) string {
	var b strings.Builder
	p := pacer{poll: poll}
	id.write(&b, &p)
	return b.String()
}

func (id LanguageID) stringLen() int {
	n := len(id.Language)
	if id.Script != "" {
		n += 1 + len(id.Script)
	}
	if id.Region != "" {
		n += 1 + len(id.Region)
	}
	for _, v := range id.Variants {
		n += 1 + len(v)
	}
	return n
}

func (id LanguageID) write(b *strings.Builder, p *pacer) {
	b.WriteString(id.Language)
	if id.Script != "" {
		b.WriteByte('-')
		b.WriteString(id.Script)
	}
	if id.Region != "" {
		b.WriteByte('-')
		b.WriteString(id.Region)
	}
	for _, v := range id.Variants {
		if p != nil {
			p.step(1)
		}
		b.WriteByte('-')
		b.WriteString(v)
	}
}

// StringLen returns the byte length of t.String() without allocating.
func (t Tag) StringLen() int {
	n := t.LanguageID.stringLen()
	for _, e := range t.Others {
		n += 1 + len(e)
	}
	if t.HasTransformed {
		n += 2 // "-t"
		if t.TLang.Language != "" {
			n += 1 + t.TLang.stringLen()
		}
		for _, k := range t.TFields {
			n += 1 + len(k.Key) + 1 + len(k.Value)
		}
	}
	if t.HasUnicode {
		n += 2 // "-u"
		for _, a := range t.Attributes {
			n += 1 + len(a)
		}
		for _, k := range t.Keywords {
			n += 1 + len(k.Key)
			if k.Value != "" {
				n += 1 + len(k.Value)
			}
		}
	}
	if t.PrivateUse != "" {
		n += 1 + len(t.PrivateUse)
	}
	return n
}

// StringPolled returns t as a language tag, with the extensions in alphabetical order of their
// singletons, calling poll periodically for large tags.
func (t Tag) StringPolled(poll func()) string {
	p := pacer{poll: poll}
	var b strings.Builder
	b.Grow(min(t.StringLen(), 1<<16))
	t.LanguageID.write(&b, &p)
	exts := slices.Clone(t.Others)
	if t.HasTransformed {
		exts = append(exts, t.transformed(&p))
	}
	if t.HasUnicode {
		exts = append(exts, t.unicode(&p))
	}
	slices.Sort(exts)
	for _, e := range exts {
		p.step(1)
		b.WriteByte('-')
		b.WriteString(e)
	}
	if t.PrivateUse != "" {
		b.WriteByte('-')
		b.WriteString(t.PrivateUse)
	}
	return b.String()
}

// unicode returns the Unicode locale extension of t with its singleton.
func (t Tag) unicode(p *pacer) string {
	var b strings.Builder
	b.WriteByte('u')
	for _, a := range t.Attributes {
		p.step(1)
		b.WriteByte('-')
		b.WriteString(a)
	}
	for _, k := range t.Keywords {
		p.step(1)
		b.WriteByte('-')
		b.WriteString(k.Key)
		if k.Value != "" {
			b.WriteByte('-')
			b.WriteString(k.Value)
		}
	}
	return b.String()
}

// transformed returns the transformed extension of t with its singleton.
func (t Tag) transformed(p *pacer) string {
	var b strings.Builder
	b.WriteByte('t')
	if t.TLang.Language != "" {
		b.WriteByte('-')
		var tb strings.Builder
		t.TLang.write(&tb, p)
		b.WriteString(lowerPolled(tb.String(), p))
	}
	for _, k := range t.TFields {
		p.step(1)
		b.WriteByte('-')
		b.WriteString(k.Key)
		b.WriteByte('-')
		b.WriteString(k.Value)
	}
	return b.String()
}

// Keyword returns the value of the keyword key of the Unicode locale extension of t, and
// reports whether t has the keyword.
func (t Tag) Keyword(key string) (string, bool) {
	for _, k := range t.Keywords {
		if k.Key == key {
			return k.Value, true
		}
	}
	return "", false
}

// WithoutUnicode returns t without its Unicode locale extension.
func (t Tag) WithoutUnicode() Tag {
	t.HasUnicode = false
	t.Attributes = nil
	t.Keywords = nil
	return t
}

// WithKeyword returns t with the Unicode locale extension keyword key set to value without
// mutating t's keyword slice. It preserves sorted key order when t.Keywords is already sorted.
func (t Tag) WithKeyword(key, value string) Tag {
	t.HasUnicode = true
	kws := make([]Keyword, 0, len(t.Keywords)+1)
	inserted := false
	for _, k := range t.Keywords {
		if k.Key == key {
			if !inserted {
				kws = append(kws, Keyword{Key: key, Value: value})
				inserted = true
			}
			continue
		}
		if !inserted && key < k.Key {
			kws = append(kws, Keyword{Key: key, Value: value})
			inserted = true
		}
		kws = append(kws, k)
	}
	if !inserted {
		kws = append(kws, Keyword{Key: key, Value: value})
	}
	t.Keywords = kws
	return t
}

// WithoutKeyword returns t with the Unicode locale extension keyword key removed, preserving
// all other Unicode locale extension keywords and attributes.
func (t Tag) WithoutKeyword(key string) Tag {
	if !t.HasUnicode || len(t.Keywords) == 0 {
		return t
	}
	first := -1
	for i, k := range t.Keywords {
		if k.Key == key {
			first = i
			break
		}
	}
	if first < 0 {
		return t
	}
	var kws []Keyword
	if len(t.Keywords) > 1 {
		kws = make([]Keyword, 0, len(t.Keywords)-1)
		kws = append(kws, t.Keywords[:first]...)
		for _, k := range t.Keywords[first+1:] {
			if k.Key != key {
				kws = append(kws, k)
			}
		}
		if len(kws) == 0 {
			kws = nil
		}
	}
	t.Keywords = kws
	if len(t.Keywords) == 0 && len(t.Attributes) == 0 {
		t.HasUnicode = false
	}
	return t
}

// BaseNamePolled returns the unicode_language_id of t as a language tag, calling poll periodically
// for long variant lists.
func (t Tag) BaseNamePolled(poll func()) string {
	return t.LanguageID.StringPolled(poll)
}

// HasDuplicate reports whether v is in list, for the calls that check the strings of one list
// in order and share seen, which starts as nil.
func HasDuplicate(seen *map[string]struct{}, list []string, v string) bool {
	const short = 8
	if *seen == nil {
		if len(list) < short {
			return slices.Contains(list, v)
		}
		*seen = make(map[string]struct{}, len(list))
		for _, w := range list {
			(*seen)[w] = struct{}{}
		}
	}
	if _, ok := (*seen)[v]; ok {
		return true
	}
	(*seen)[v] = struct{}{}
	return false
}

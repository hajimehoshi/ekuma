// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package localetag parses Unicode BCP 47 locale identifiers.
package localetag

import (
	"hash/maphash"
	"slices"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/limits"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

var duplicateHashSeed = maphash.MakeSeed()

func appendCharged[T any](poller poll.Poller, s []T, v T) []T {
	if len(s) == cap(s) {
		var newCap int
		switch {
		case cap(s) == 0:
			newCap = 1
		case cap(s) < 8:
			newCap = cap(s) * 2
		default:
			newCap = cap(s) + cap(s)/2
		}
		grown := poll.MakeSliceCap[T](poller, len(s), newCap)
		poll.Copy(poller, grown, s)
		s = grown
	}
	return append(s, v)
}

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

// IsPlaceholderRegion reports whether the region subtag r, in canonical case, is the unknown
// region or a region of a pseudo-locale, which CLDR names although they are no territory.
func IsPlaceholderRegion(r string) bool {
	return r == "ZZ" || r == "XA" || r == "XB"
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
	//ekuma:bounded-loop unexported helper only called on validated subtags of length <= 8
	for i := range len(s) {
		c := s[i]
		if !('a' <= c && c <= 'z') {
			return false
		}
	}
	return true
}

func isDigit(s string) bool {
	//ekuma:bounded-loop unexported helper only called on validated subtags of length <= 3
	for i := range len(s) {
		c := s[i]
		if !('0' <= c && c <= '9') {
			return false
		}
	}
	return true
}

func isAlphanum(s string) bool {
	//ekuma:bounded-loop unexported helper only called on validated subtags of length <= 8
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

// pollWeight advances a [poll.Pacer] so loops poll every [pollStep] items.
const pollWeight = poll.Interval / pollStep

// Lower returns s in ASCII lower case.
func Lower(poller poll.Poller, s string) string {
	var p poll.Pacer
	res := lower(poller, s, len(s), &p)
	p.Flush(poller)
	return res
}

func lower(poller poll.Poller, s string, backingLen int, p *poll.Pacer) string {
	firstUpper := -1
	for i := 0; i < len(s); {
		end := i + min(pollStep, len(s)-i)
		for j := i; j < end; j++ {
			if c := s[j]; 'A' <= c && c <= 'Z' {
				firstUpper = j
				break
			}
		}
		if firstUpper >= 0 {
			break
		}
		p.Steps(poller, (end-i)*pollWeight)
		i = end
	}
	if firstUpper < 0 {
		if limits.ShouldDetach(len(s), backingLen) {
			return wtf8.Clone(poller, s)
		}
		return s
	}
	if len(s) <= pollStep || poller == nil {
		buf := poll.MakeSlice[byte](poller, len(s))
		//ekuma:bounded-bulk guarded by len(s) <= pollStep || poller == nil
		copy(buf[:firstUpper], s[:firstUpper])
		//ekuma:bounded-chunk unpolled branch is guarded by len(s) <= pollStep (when poller != nil) and chunked loop processes <= pollStep bytes per outer poll
		for j := firstUpper; j < len(s); j++ {
			c := s[j]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf[j] = c
		}
		return string(buf)
	}
	var b poll.StringBuilder
	b.Grow(poller, min(len(s), pollStep))
	for i := 0; i < firstUpper; {
		end := i + min(pollStep, firstUpper-i)
		b.WriteString(poller, s[i:end])
		p.Steps(poller, (end-i)*pollWeight)
		i = end
	}
	var tmp [4096]byte
	for i := firstUpper; i < len(s); {
		end := i + min(pollStep, len(s)-i)
		//ekuma:bounded-chunk unpolled branch is guarded by len(s) <= pollStep (when poller != nil) and chunked loop processes <= pollStep bytes per outer poll
		for pos := i; pos < end; {
			n := min(len(tmp), end-pos)
			for j := range n {
				c := s[pos+j]
				if 'A' <= c && c <= 'Z' {
					c += 'a' - 'A'
				}
				tmp[j] = c
			}
			b.Write(poller, tmp[:n])
			pos += n
		}
		p.Steps(poller, (end-i)*pollWeight)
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

// IsType reports whether s, in lower case, matches the type production of a Unicode locale
// identifier, calling poller periodically for long inputs.
func IsType(poller poll.Poller, s string) bool {
	if s == "" {
		return false
	}
	var p poll.Pacer
	for start := 0; ; {
		p.Steps(poller, pollWeight)
		end := start
		//ekuma:bounded-loop inner subtag scan is capped at end-start <= 8 and outer loop polls via p.Steps
		for end < len(s) && s[end] != '-' && end-start <= 8 {
			end++
		}
		t := s[start:end]
		if len(t) < 3 || len(t) > 8 || !isAlphanum(t) {
			p.Flush(poller)
			return false
		}
		if end == len(s) {
			p.Flush(poller)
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
	poller   poll.Poller
	p        poll.Pacer
}

func newSubtagScanner(poller poll.Poller, s string) subtagScanner {
	sc := subtagScanner{
		s:      s,
		poller: poller,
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
	sc.p.Steps(sc.poller, pollWeight)
	start := sc.pos
	i := start
	hasUpper := false
	//ekuma:bounded-loop subtag scan fails once i-start >= 8 so both loops run at most 8 iterations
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
		//ekuma:bounded-loop subtag scan fails once i-start >= 8 so both loops run at most 8 iterations
		for j := range len(raw) {
			c := raw[j]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf[j] = c
		}
		sc.cur = string(buf[:len(raw)])
	} else if limits.ShouldDetach(len(raw), len(sc.s)) {
		var buf [8]byte
		copy(buf[:], raw)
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
	var seen SeenSet
	for !sc.done && IsVariantSubtag(sc.cur) {
		if HasDuplicate(sc.poller, &seen, id.Variants, sc.cur) {
			return id, false
		}
		id.Variants = appendCharged(sc.poller, id.Variants, sc.cur)
		sc.advance()
	}
	return id, !sc.bad
}

// Parse parses s as a structurally valid language tag in the sense of ECMA-402: a Unicode
// BCP 47 locale identifier without duplicate variants or singletons. It keeps the order of
// the subtags.
// Parse parses a Unicode BCP 47 locale identifier, calling poller periodically for long inputs.
func Parse(poller poll.Poller, s string) (Tag, bool) {
	var t Tag
	sc := newSubtagScanner(poller, s)
	defer sc.p.Flush(poller)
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
			t.PrivateUse = lower(sc.poller, s[extStart:end], len(s), &sc.p)
		case 'u':
			t.HasUnicode = true
			hasAny := false
			for !sc.done && len(sc.cur) >= 3 && isAlphanum(sc.cur) {
				hasAny = true
				t.Attributes = appendCharged(sc.poller, t.Attributes, sc.cur)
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
					k.Value = lower(sc.poller, s[valStart:valEnd], len(s), &sc.p)
				}
				t.Keywords = appendCharged(sc.poller, t.Keywords, k)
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
				k.Value = lower(sc.poller, s[valStart:valEnd], len(s), &sc.p)
				t.TFields = appendCharged(sc.poller, t.TFields, k)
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
			t.Others = append(t.Others, lower(sc.poller, s[extStart:end], len(s), &sc.p))
		}
	}
	if sc.bad {
		return t, false
	}
	return t, true
}

// String returns id as a language tag, calling poller periodically for long variant lists.
func (id LanguageID) String(poller poll.Poller) string {
	var b poll.StringBuilder
	var p poll.Pacer
	n := id.stringLen(poller, &p)
	b.Grow(poller, min(n, pollStep))
	id.write(poller, &b, &p)
	p.Flush(poller)
	return b.String()
}

func (id LanguageID) stringLen(poller poll.Poller, p *poll.Pacer) int {
	n := len(id.Language)
	if id.Script != "" {
		n += 1 + len(id.Script)
	}
	if id.Region != "" {
		n += 1 + len(id.Region)
	}
	for _, v := range id.Variants {
		if p != nil {
			p.Steps(poller, pollWeight)
		}
		n += 1 + len(v)
	}
	return n
}

func (id LanguageID) write(poller poll.Poller, b *poll.StringBuilder, p *poll.Pacer) {
	b.WriteString(poller, id.Language)
	if id.Script != "" {
		b.AppendByte(poller, '-')
		b.WriteString(poller, id.Script)
	}
	if id.Region != "" {
		b.AppendByte(poller, '-')
		b.WriteString(poller, id.Region)
	}
	for _, v := range id.Variants {
		if p != nil {
			p.Steps(poller, pollWeight)
		}
		b.AppendByte(poller, '-')
		b.WriteString(poller, v)
	}
}

// StringLen returns the byte length of t.String() without allocating.
func (t Tag) StringLen(poller poll.Poller) int {
	var p poll.Pacer
	n := t.stringLen(poller, &p)
	p.Flush(poller)
	return n
}

func (t Tag) stringLen(poller poll.Poller, p *poll.Pacer) int {
	n := t.LanguageID.stringLen(poller, p)
	for _, e := range t.Others {
		if p != nil {
			p.Steps(poller, pollWeight)
		}
		n += 1 + len(e)
	}
	if t.HasTransformed {
		n += 2 // "-t"
		if t.TLang.Language != "" {
			n += 1 + t.TLang.stringLen(poller, p)
		}
		for _, k := range t.TFields {
			if p != nil {
				p.Steps(poller, pollWeight)
			}
			n += 1 + len(k.Key) + 1 + len(k.Value)
		}
	}
	if t.HasUnicode {
		n += 2 // "-u"
		for _, a := range t.Attributes {
			if p != nil {
				p.Steps(poller, pollWeight)
			}
			n += 1 + len(a)
		}
		for _, k := range t.Keywords {
			if p != nil {
				p.Steps(poller, pollWeight)
			}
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

// String returns t as a language tag, with the extensions in alphabetical order of their
// singletons, calling poller periodically for large tags.
func (t Tag) String(poller poll.Poller) string {
	var p poll.Pacer
	var b poll.StringBuilder
	n := t.stringLen(poller, &p)
	b.Grow(poller, min(n, pollStep))
	t.LanguageID.write(poller, &b, &p)
	exts := slices.Clone(t.Others)
	if t.HasTransformed {
		exts = append(exts, "t")
	}
	if t.HasUnicode {
		exts = append(exts, "u")
	}
	slices.Sort(exts)
	for _, e := range exts {
		p.Steps(poller, pollWeight)
		b.AppendByte(poller, '-')
		switch e {
		case "t":
			t.writeTransformed(poller, &b, &p)
		case "u":
			t.writeUnicode(poller, &b, &p)
		default:
			writeExtension(poller, &b, e)
		}
	}
	if t.PrivateUse != "" {
		b.AppendByte(poller, '-')
		writeExtension(poller, &b, t.PrivateUse)
	}
	p.Flush(poller)
	return b.String()
}

func writeExtension(poller poll.Poller, b *poll.StringBuilder, s string) {
	b.WriteString(poller, s)
}

func (t Tag) writeUnicode(poller poll.Poller, b *poll.StringBuilder, p *poll.Pacer) {
	b.AppendByte(poller, 'u')
	for _, a := range t.Attributes {
		p.Steps(poller, pollWeight)
		b.AppendByte(poller, '-')
		b.WriteString(poller, a)
	}
	for _, k := range t.Keywords {
		p.Steps(poller, pollWeight)
		b.AppendByte(poller, '-')
		b.WriteString(poller, k.Key)
		if k.Value != "" {
			b.AppendByte(poller, '-')
			writeExtension(poller, b, k.Value)
		}
	}
}

func (t Tag) writeTransformed(poller poll.Poller, b *poll.StringBuilder, p *poll.Pacer) {
	b.AppendByte(poller, 't')
	if t.TLang.Language != "" {
		b.AppendByte(poller, '-')
		id := t.TLang
		id.Language = lower(poller, id.Language, len(id.Language), p)
		id.Script = lower(poller, id.Script, len(id.Script), p)
		id.Region = lower(poller, id.Region, len(id.Region), p)
		variants := id.Variants
		id.Variants = nil
		id.write(poller, b, p)
		for _, v := range variants {
			p.Steps(poller, pollWeight)
			b.AppendByte(poller, '-')
			b.WriteString(poller, lower(poller, v, len(v), p))
		}
	}
	for _, k := range t.TFields {
		p.Steps(poller, pollWeight)
		b.AppendByte(poller, '-')
		b.WriteString(poller, k.Key)
		b.AppendByte(poller, '-')
		writeExtension(poller, b, k.Value)
	}
}

// Keyword returns the value of the keyword key of the Unicode locale extension of t, and
// reports whether t has the keyword.
func (t Tag) Keyword(key string) (string, bool) {
	//ekuma:bounded-loop called only on canonicalized tags with unique 2-character ASCII keys (<= 1296 entries)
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
	//ekuma:bounded-alloc Unicode locale extension keyword list
	kws := make([]Keyword, 0, len(t.Keywords)+1)
	inserted := false
	//ekuma:bounded-loop called only on canonicalized tags with unique 2-character ASCII keys (<= 1296 entries)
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
	//ekuma:bounded-loop called only on canonicalized tags with unique 2-character ASCII keys (<= 1296 entries)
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
		//ekuma:bounded-alloc Unicode locale extension keyword list
		kws = make([]Keyword, 0, len(t.Keywords)-1)
		kws = poll.AppendSlice(poll.Bounded, kws, t.Keywords[:first]...)
		//ekuma:bounded-loop called only on canonicalized tags with unique 2-character ASCII keys (<= 1296 entries)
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

// BaseName returns the unicode_language_id of t as a language tag, calling poller periodically
// for long variant lists.
func (t Tag) BaseName(poller poll.Poller) string {
	return t.LanguageID.String(poller)
}

func equalString(poller poll.Poller, a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) < poll.WorkThreshold {
		return a == b
	}
	for start, end := range poll.Ranges(poller, len(a), poll.Interval) {
		if a[start:end] != b[start:end] {
			return false
		}
	}
	return true
}

func hashString(poller poll.Poller, s string) uint64 {
	var h maphash.Hash
	h.SetSeed(duplicateHashSeed)
	for start, end := range poll.Ranges(poller, len(s), poll.Interval) {
		h.WriteString(s[start:end])
	}
	return h.Sum64()
}

// SeenSet tracks previously seen strings for [HasDuplicate].
// The zero value is ready to use.
type SeenSet struct {
	short     map[string]struct{}
	shortCap  int
	byHash    map[uint64][]string
	byHashCap int
}

func (s *SeenSet) add(poller poll.Poller, v string) bool {
	if len(v) < poll.WorkThreshold {
		if s.short == nil {
			s.shortCap = 8
			s.short = poll.MakeMap[string, struct{}](poller, s.shortCap)
		} else if _, ok := s.short[v]; ok {
			return true
		}
		if len(s.short) >= s.shortCap {
			s.shortCap *= 2
			poll.BeforeAllocFor[struct {
				key   string
				value struct{}
			}](poller, s.shortCap)
		}
		s.short[v] = struct{}{}
		return false
	}
	h := hashString(poller, v)
	if s.byHash != nil {
		for _, w := range s.byHash[h] {
			if equalString(poller, w, v) {
				return true
			}
		}
	} else {
		s.byHashCap = 8
		s.byHash = poll.MakeMap[uint64, []string](poller, s.byHashCap)
	}
	if len(s.byHash) >= s.byHashCap {
		s.byHashCap *= 2
		poll.BeforeAllocFor[struct {
			key   uint64
			value []string
		}](poller, s.byHashCap)
	}
	s.byHash[h] = appendCharged(poller, s.byHash[h], v)
	return false
}

// HasDuplicate reports whether v is in list, for the calls that check the strings of one list
// in order and share seen, which starts as zero.
func HasDuplicate(poller poll.Poller, seen *SeenSet, list []string, v string) bool {
	const short = 8
	if seen.short == nil && seen.byHash == nil {
		if len(list) < short {
			for _, w := range list {
				if equalString(poller, w, v) {
					return true
				}
			}
			return false
		}
		//ekuma:bounded-loop map initialization loop only runs once when len(list) reaches short (8)
		for _, w := range list {
			seen.add(poller, w)
		}
	}
	return seen.add(poller, v)
}

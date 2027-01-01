// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package number

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/intl/plural"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// rangePart is a part of a formatted range of numbers.
type rangePart struct {
	Type  string
	Value wtf8.BackedString
	// Source is "startRange", "endRange" or "shared".
	Source string
}

// maxRangePartSlice bounds the length of a []rangePart slice against makeslice byte-size overflow.
// rangePart holds two strings (4 words) and a wtf8.BackedString (3 words), totaling 7 words.
const maxRangePartSlice = math.MaxInt / (7 * (strconv.IntSize / 8))

func appendWithSource(poller poll.Poller, dst []rangePart, parts []Part, source string) []rangePart {
	var pacer poll.Pacer
	for _, p := range parts {
		pacer.Step(poller)
		dst = poll.Append(poller, dst, rangePart{
			Type:   p.Type,
			Value:  p.Value,
			Source: source,
		})
	}
	pacer.Flush(poller)
	return dst
}

func withSource(poller poll.Poller, parts []Part, source string) []rangePart {
	return appendWithSource(poller, poll.MakeSliceCap[rangePart](poller, 0, len(parts)), parts, source)
}

func hasNonSignAffix(parts ...[]Part) bool {
	//ekuma:bounded-loop scans fixed CLDR middle affix parts (not digit parts)
	for _, ps := range parts {
		//ekuma:bounded-loop scans fixed CLDR middle affix parts (not digit parts)
		for _, p := range ps {
			switch p.Type {
			case "minusSign", "plusSign", "literal":
				continue
			default:
				return true
			}
		}
	}
	return false
}

func codePoints(ver unicodeversion.Version, parts ...[]Part) int {
	n := 0
	//ekuma:bounded-loop counts runes in fixed CLDR middle/outer affix parts (not digit parts)
	for _, ps := range parts {
		//ekuma:bounded-loop counts runes in fixed CLDR middle/outer affix parts (not digit parts)
		for _, p := range ps {
			//ekuma:bounded-loop counts runes in fixed CLDR middle/outer affix parts (not digit parts)
			for _, r := range p.Value.Str {
				if !regexp.HasProperty(ver, "Bidi_Control", r) {
					n++
				}
			}
		}
	}
	return n
}

// FormatRangeLimited formats the range x..y bounded to at most maxBytes bytes and maxParts
// parts. It reports false when either bound is exceeded.
func (f *Formatter) FormatRangeLimited(poller poll.Poller, x, y Decimal, maxBytes, maxParts int) ([]rangePart, bool) {
	if maxBytes <= 0 || maxParts <= 0 {
		return nil, false
	}
	return f.formatRangeParts(poller, x, y, false, maxBytes, maxParts)
}

// FormatRangeToStringLimited formats a range as a string bounded to at most maxBytes bytes,
// joining integer digit groups into single parts so range formatting does not materialize
// per-group part slices.
func (f *Formatter) FormatRangeToStringLimited(poller poll.Poller, x, y Decimal, maxBytes int) (string, bool) {
	s, ok := f.FormatRangeToStringBacked(poller, x, y, maxBytes)
	return s.Str, ok
}

// FormatRangeToStringBacked is [Formatter.FormatRangeToStringLimited] returning a BackedString
// with the output's backing size.
func (f *Formatter) FormatRangeToStringBacked(poller poll.Poller, x, y Decimal, maxBytes int) (wtf8.BackedString, bool) {
	if maxBytes <= 0 {
		return wtf8.BackedString{}, false
	}
	parts, ok := f.formatRangeParts(poller, x, y, true, maxBytes, math.MaxInt)
	if !ok {
		return wtf8.BackedString{}, false
	}
	var b poll.StringBuilder
	var pacer poll.Pacer
	for _, p := range parts {
		pacer.Step(poller)
		if len(p.Value.Str) > maxBytes-b.Len() {
			pacer.Flush(poller)
			return wtf8.BackedString{}, false
		}
		b.WriteString(poller, p.Value.Str)
	}
	pacer.Flush(poller)
	return wtf8.FromStringBuilder(poller, &b), true
}

func (f *Formatter) formatRangeParts(poller poll.Poller, x, y Decimal, joined bool, maxBytes, maxParts int) ([]rangePart, bool) {
	if maxBytes <= 0 || maxParts <= 0 {
		return nil, false
	}
	partLimit := min(maxParts, maxRangePartSlice)
	xf := f.format(poller, x, false, joined, maxBytes, partLimit)
	if xf.tooLarge {
		return nil, false
	}
	yf := f.format(poller, y, false, joined, maxBytes, partLimit)
	if yf.tooLarge {
		return nil, false
	}
	if partsEqual(poller, f.parts(poller, xf), f.parts(poller, yf)) {
		af := f.format(poller, x, true, joined, maxBytes, partLimit)
		if af.tooLarge {
			return nil, false
		}
		afParts := f.parts(poller, af)
		if len(afParts) > partLimit {
			return nil, false
		}
		out := withSource(poller, afParts, "shared")
		if !rangeBytesWithin(poller, out, maxBytes) {
			return nil, false
		}
		return out, true
	}

	// The unit or currency name is the same on both sides, so it is shown once.
	collapseOuter := true
	// Compact affixes and sign-only affixes are never collapsed: collapsing a
	// compact suffix collides ranges such as [3, 5000] and [3000, 5000], and
	// collapsing a sign-only affix collides negative ranges such as [-10, -5]
	// with [-10, 5] (ECMA-402 §16.5.20, UTS #35 Part 3). A compact literal that
	// supplies the entire number also belongs to its endpoint.
	collapseMiddle := len(xf.number) > 0 && len(yf.number) > 0 &&
		xf.compactMag < 0 && yf.compactMag < 0 &&
		hasNonSignAffix(xf.middlePrefix, xf.middleSuffix) &&
		xf.middleKey == yf.middleKey &&
		codePoints(f.ver, xf.middlePrefix, xf.middleSuffix) > 1 &&
		partsEqual(poller, xf.middlePrefix, yf.middlePrefix) &&
		partsEqual(poller, xf.middleSuffix, yf.middleSuffix)

	rangePattern := f.d.number("R")
	//ekuma:bounded-stdlib checks short CLDR range pattern
	if !strings.Contains(rangePattern, "{0}") {
		rangePattern = "{0}–{1}"
	}
	//ekuma:bounded-stdlib rangePattern is a CLDR number range pattern
	_, rest, _ := strings.Cut(rangePattern, "{0}")
	//ekuma:bounded-stdlib rest is a CLDR number range pattern
	sep, _, _ := strings.Cut(rest, "{1}")
	repeat := len(xf.exponent) > 0 ||
		!collapseMiddle && codePoints(f.ver, xf.middlePrefix, xf.middleSuffix) > 0 ||
		!collapseOuter && codePoints(f.ver, xf.outerPrefix, xf.outerSuffix) > 0
	if repeat && sep != "" {
		if r, _ := utf8.DecodeRuneInString(sep); !f.isSpace(r) {
			//ekuma:bounded-alloc short CLDR range separator
			sep = " " + sep
		}
		if r, _ := utf8.DecodeLastRuneInString(sep); !f.isSpace(r) {
			sep += " "
		}
	}

	side := func(r *formatted) []Part {
		body := surroundParts(poller, nil, r.number, r.exponent)
		if !collapseMiddle {
			body = f.wrapMiddle(poller, r.middlePrefix, body, r.middleSuffix)
		}
		if !collapseOuter {
			body = surroundParts(poller, r.outerPrefix, body, r.outerSuffix)
		}
		return body
	}
	start := side(xf)
	end := side(yf)

	var prefix, suffix []Part
	if collapseMiddle {
		// The affixes surround the whole range, so the currency spacing depends on the
		// outermost digits.
		var bounds [2]Part
		var body []Part
		switch {
		case len(start) > 0 && len(end) > 0:
			bounds[0], bounds[1] = start[0], end[len(end)-1]
			body = bounds[:]
		case len(start) > 0:
			bounds[0], bounds[1] = start[0], start[len(start)-1]
			body = bounds[:]
		case len(end) > 0:
			bounds[0], bounds[1] = end[0], end[len(end)-1]
			body = bounds[:]
		}
		before, after := f.currencySpacing(xf.middlePrefix, body, xf.middleSuffix)
		prefix = poll.AppendSlice(poller, xf.middlePrefix[:len(xf.middlePrefix):len(xf.middlePrefix)], before...)
		suffix = poll.AppendSlice(poller, after, xf.middleSuffix...)
	}
	if collapseOuter && xf.hasOuter {
		o := &formatted{}
		c := plural.SelectRange(f.pluralLocale, f.pluralOf(poller, xf.pluralString, xf.pluralExponent), f.pluralOf(poller, yf.pluralString, yf.pluralExponent))
		f.setOuter(poller, o, c)
		if o.omitsNumber {
			// A shared unit pattern needs a placeholder for the two endpoints.
			f.setOuter(poller, o, "other")
		}
		prefix = poll.AppendSlice(poller, o.outerPrefix[:len(o.outerPrefix):len(o.outerPrefix)], prefix...)
		suffix = poll.AppendSlice(poller, suffix, o.outerSuffix...)
	}

	totalParts := int64(len(prefix)) + int64(len(start)) + 1 + int64(len(end)) + int64(len(suffix))
	if totalParts > int64(partLimit) {
		return nil, false
	}

	//ekuma:bounded-narrow totalParts <= partLimit <= maxRangePartSlice <= math.MaxInt
	out := poll.MakeSliceCap[rangePart](poller, 0, int(totalParts))
	out = appendWithSource(poller, out, prefix, "shared")
	out = appendWithSource(poller, out, start, "startRange")
	out = append(out, rangePart{
		Type:   "literal",
		Value:  wtf8.OwnedBackedString(sep),
		Source: "shared",
	})
	out = appendWithSource(poller, out, end, "endRange")
	out = appendWithSource(poller, out, suffix, "shared")
	out = mergeRangeLiterals(poller, out)
	if !rangeBytesWithin(poller, out, maxBytes) {
		return nil, false
	}
	return out, true
}

func partsEqual(poller poll.Poller, a, b []Part) bool {
	var ia, ib, oa, ob int
	var pacer poll.Pacer
	for {
		for ia < len(a) && oa == len(a[ia].Value.Str) {
			pacer.Step(poller)
			ia++
			oa = 0
		}
		for ib < len(b) && ob == len(b[ib].Value.Str) {
			pacer.Step(poller)
			ib++
			ob = 0
		}
		if ia == len(a) || ib == len(b) {
			pacer.Flush(poller)
			return ia == len(a) && ib == len(b)
		}
		sa, sb := a[ia].Value.Str[oa:], b[ib].Value.Str[ob:]
		n := min(min(len(sa), len(sb)), scanStep)
		pacer.Steps(poller, n)
		if sa[:n] != sb[:n] {
			pacer.Flush(poller)
			return false
		}
		oa += n
		ob += n
	}
}

func rangeBytesWithin(poller poll.Poller, parts []rangePart, maxBytes int) bool {
	if maxBytes < 0 {
		return false
	}
	var total int64
	var pacer poll.Pacer
	for _, p := range parts {
		pacer.Step(poller)
		total += int64(len(p.Value.Str))
		if total > int64(maxBytes) {
			pacer.Flush(poller)
			return false
		}
	}
	pacer.Flush(poller)
	return true
}

// mergeRangeLiterals merges adjacent literal parts of the same source in place.
func mergeRangeLiterals(poller poll.Poller, parts []rangePart) []rangePart {
	out := parts[:0]
	var pacer poll.Pacer
	for _, p := range parts {
		pacer.Step(poller)
		if p.Value.Str == "" {
			continue
		}
		//ekuma:bounded-stdlib Source is a short static range part source ("startRange", "endRange", "shared")
		if n := len(out); n > 0 && p.Type == "literal" && out[n-1].Type == "literal" && out[n-1].Source == p.Source {
			//ekuma:bounded-alloc merges adjacent short CLDR pattern literals
			out[n-1].Value = wtf8.OwnedBackedString(out[n-1].Value.Str + p.Value.Str)
			continue
		}
		//ekuma:bounded-alloc in-place compaction of parts[:0]
		out = append(out, p)
	}
	pacer.Flush(poller)
	return out
}

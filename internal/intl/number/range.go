// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package number

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/intl/plural"
)

// rangePart is a part of a formatted range of numbers.
type rangePart struct {
	Type  string
	Value string
	// Source is "startRange", "endRange" or "shared".
	Source string
}

func withSource(parts []Part, source string, poll func()) []rangePart {
	out := make([]rangePart, 0, len(parts))
	for i, p := range parts {
		if poll != nil && i > 0 && i&(pollGroups-1) == 0 {
			poll()
		}
		out = append(out, rangePart{
			Type:   p.Type,
			Value:  p.Value,
			Source: source,
		})
	}
	return out
}

func codePoints(parts ...[]Part) int {
	n := 0
	for _, ps := range parts {
		for _, p := range ps {
			n += utf8.RuneCountInString(p.Value)
		}
	}
	return n
}

// formatRange implements PartitionNumberRangePattern for x and y, which are not
// not-a-number. poll, which may be nil, is called now and then during a long number, and may
// stop the formatting by panicking.
func (f *Formatter) formatRange(x, y Decimal, poll func()) []rangePart {
	parts, _ := f.FormatRangeLimited(x, y, math.MaxInt, math.MaxInt, poll)
	return parts
}

// FormatRangeLimited is [Formatter.formatRange] bounded to at most maxBytes bytes and maxParts
// parts. It reports false when either bound is exceeded.
func (f *Formatter) FormatRangeLimited(x, y Decimal, maxBytes, maxParts int, poll func()) ([]rangePart, bool) {
	if maxBytes <= 0 || maxParts <= 0 {
		return nil, false
	}
	return f.formatRangeParts(x, y, false, maxBytes, maxParts, poll)
}

// FormatRangeToStringLimited formats a range as a string bounded to at most maxBytes bytes,
// joining integer digit groups into single parts so range formatting does not materialize
// per-group part slices.
func (f *Formatter) FormatRangeToStringLimited(x, y Decimal, maxBytes int, poll func()) (string, bool) {
	if maxBytes <= 0 {
		return "", false
	}
	parts, ok := f.formatRangeParts(x, y, true, maxBytes, math.MaxInt, poll)
	if !ok {
		return "", false
	}
	var b strings.Builder
	for i, p := range parts {
		if poll != nil && i > 0 && i&(pollGroups-1) == 0 {
			poll()
		}
		if len(p.Value) > maxBytes-b.Len() {
			return "", false
		}
		b.WriteString(p.Value)
	}
	return b.String(), true
}

func (f *Formatter) formatRangeParts(x, y Decimal, joined bool, maxBytes, maxParts int, poll func()) ([]rangePart, bool) {
	if maxBytes <= 0 || maxParts <= 0 {
		return nil, false
	}
	xf := f.format(x, false, joined, maxBytes, maxParts, poll)
	if xf.tooLarge {
		return nil, false
	}
	yf := f.format(y, false, joined, maxBytes, maxParts, poll)
	if yf.tooLarge {
		return nil, false
	}
	if stringPolled(f.parts(xf, poll), poll) == stringPolled(f.parts(yf, poll), poll) {
		af := f.format(x, true, joined, maxBytes, maxParts, poll)
		if af.tooLarge {
			return nil, false
		}
		out := withSource(f.parts(af, poll), "shared", poll)
		if len(out) > maxParts {
			return nil, false
		}
		if !rangeBytesWithin(out, maxBytes, poll) {
			return nil, false
		}
		return out, true
	}

	// The unit or currency name is the same on both sides, so it is shown once.
	collapseOuter := true
	// A compact literal that supplies the entire number belongs to its endpoint.
	collapseMiddle := len(xf.number) > 0 && len(yf.number) > 0 && xf.middleKey == yf.middleKey &&
		stringPolled(xf.middlePrefix, poll)+stringPolled(xf.middleSuffix, poll) != "" &&
		codePoints(xf.middlePrefix, xf.middleSuffix) > 1 &&
		stringPolled(xf.middlePrefix, poll) == stringPolled(yf.middlePrefix, poll) &&
		stringPolled(xf.middleSuffix, poll) == stringPolled(yf.middleSuffix, poll)

	rangePattern := f.d.number("R")
	if !strings.Contains(rangePattern, "{0}") {
		rangePattern = "{0}–{1}"
	}
	_, rest, _ := strings.Cut(rangePattern, "{0}")
	sep, _, _ := strings.Cut(rest, "{1}")
	repeat := len(xf.exponent) > 0 ||
		!collapseMiddle && codePoints(xf.middlePrefix, xf.middleSuffix) > 0 ||
		!collapseOuter && codePoints(xf.outerPrefix, xf.outerSuffix) > 0
	if repeat && sep != "" {
		if r, _ := utf8.DecodeRuneInString(sep); !unicode.IsSpace(r) {
			sep = " " + sep
		}
		if r, _ := utf8.DecodeLastRuneInString(sep); !unicode.IsSpace(r) {
			sep += " "
		}
	}

	side := func(r *formatted) []Part {
		body := append(r.number[:len(r.number):len(r.number)], r.exponent...)
		if !collapseMiddle {
			body = f.wrapMiddle(r.middlePrefix, body, r.middleSuffix)
		}
		if !collapseOuter {
			body = append(append(r.outerPrefix[:len(r.outerPrefix):len(r.outerPrefix)], body...), r.outerSuffix...)
		}
		return body
	}
	start := side(xf)
	end := side(yf)

	var prefix, suffix []Part
	if collapseMiddle {
		// The affixes surround the whole range, so the currency spacing depends on the
		// outermost digits.
		before, after := f.currencySpacing(xf.middlePrefix, append(start[:len(start):len(start)], end...), xf.middleSuffix)
		prefix = append(xf.middlePrefix[:len(xf.middlePrefix):len(xf.middlePrefix)], before...)
		suffix = append(after, xf.middleSuffix...)
	}
	if collapseOuter && xf.hasOuter {
		o := &formatted{}
		c := plural.SelectRange(f.pluralLocale, f.pluralOf(xf.pluralString, xf.pluralExponent, poll), f.pluralOf(yf.pluralString, yf.pluralExponent, poll))
		f.setOuter(o, c, poll)
		if o.omitsNumber {
			// A shared unit pattern needs a placeholder for the two endpoints.
			f.setOuter(o, "other", poll)
		}
		prefix = append(o.outerPrefix[:len(o.outerPrefix):len(o.outerPrefix)], prefix...)
		suffix = append(suffix, o.outerSuffix...)
	}

	if int64(len(prefix))+int64(len(start))+1+int64(len(end))+int64(len(suffix)) > int64(maxParts) {
		return nil, false
	}

	var out []rangePart
	out = append(out, withSource(prefix, "shared", poll)...)
	out = append(out, withSource(start, "startRange", poll)...)
	out = append(out, rangePart{
		Type:   "literal",
		Value:  sep,
		Source: "shared",
	})
	out = append(out, withSource(end, "endRange", poll)...)
	out = append(out, withSource(suffix, "shared", poll)...)
	out = mergeRangeLiterals(out, poll)
	if !rangeBytesWithin(out, maxBytes, poll) {
		return nil, false
	}
	return out, true
}

func rangeBytesWithin(parts []rangePart, maxBytes int, poll func()) bool {
	if maxBytes < 0 {
		return false
	}
	var total int64
	for i, p := range parts {
		if poll != nil && i > 0 && i&(pollGroups-1) == 0 {
			poll()
		}
		total += int64(len(p.Value))
		if total > int64(maxBytes) {
			return false
		}
	}
	return true
}

// mergeRangeLiterals merges adjacent literal parts of the same source.
func mergeRangeLiterals(parts []rangePart, poll func()) []rangePart {
	var out []rangePart
	for i, p := range parts {
		if poll != nil && i > 0 && i&(pollGroups-1) == 0 {
			poll()
		}
		if p.Value == "" {
			continue
		}
		if n := len(out); n > 0 && p.Type == "literal" && out[n-1].Type == "literal" && out[n-1].Source == p.Source {
			out[n-1].Value += p.Value
			continue
		}
		out = append(out, p)
	}
	return out
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package list formats lists as Intl.ListFormat does.
package list

import (
	"errors"
	"math"
	"strings"

	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/regexp"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// part is a part of a formatted list.
type part struct {
	// Type is "element" or "literal".
	Type  string
	Value wtf8.String
	// Index is the input list index for "element" parts, or -1 for "literal" parts.
	Index int
}

// splitPat is a pre-split pattern with {0} followed by {1} as its only placeables.
type splitPat struct {
	pre, mid, post string
	ok             bool
}

// Formatter formats lists of a locale, type and style.
type Formatter struct {
	start, middle, end, pair          string
	startSplit, middleSplit, endSplit splitPat
	pairSplit                         splitPat
	// language is the language subtag of the locale of the patterns.
	language string
	ver      unicodeversion.Version
}

// NewFormatter returns a formatter for Unicode version ver, the CLDR locale l, the type
// ("conjunction", "disjunction" or "unit") and the style ("long", "short" or "narrow").
func NewFormatter(ver unicodeversion.Version, l locale.CLDR, typ, style string) *Formatter {
	var typeCode string
	switch typ {
	case "conjunction":
		typeCode = "c"
	case "disjunction":
		typeCode = "d"
	case "unit":
		typeCode = "u"
	}
	//ekuma:bounded-alloc 2-byte CLDR list pattern prefix
	prefix := typeCode + style[:1]
	get := func(k string) string {
		//ekuma:bounded-alloc 3-byte CLDR list pattern key
		v, _ := locale.LookupField(cldr.ListPatterns, l, prefix+k)
		return v
	}
	//ekuma:bounded-stdlib l is a CLDR data locale ID (<= 16 bytes)
	lang, _, _ := strings.Cut(string(l), "-")
	start := get("s")
	middle := get("m")
	end := get("e")
	pair := get("2")
	return &Formatter{
		start:       start,
		middle:      middle,
		end:         end,
		pair:        pair,
		startSplit:  makeSplitPattern(start),
		middleSplit: makeSplitPattern(middle),
		endSplit:    makeSplitPattern(end),
		pairSplit:   makeSplitPattern(pair),
		language:    lang,
		ver:         ver,
	}
}

// listPollWeight advances a [poll.Pacer] so loops poll every 1 << 13 items.
const listPollWeight = poll.Interval / (1 << 13)

// maxInitialPartsCap caps the initial parts slice capacity hint.
const maxInitialPartsCap = 1 << 13

var (
	// ErrTooManyParts is returned when formatting exceeds the part limit.
	ErrTooManyParts = errors.New("list: too many parts")
	// ErrOutputTooLong is returned when formatting exceeds the output byte limit.
	ErrOutputTooLong = errors.New("list: output too long")
)

// FormatTo writes the formatted list directly into dst without materializing parts,
// enforcing at most maxParts logical parts and dst.Limit output bytes.
func (f *Formatter) FormatTo(poller poll.Poller, dst *wtf8.LimitedBuilder, list []wtf8.String, maxParts int) error {
	if maxParts < 0 {
		return ErrTooManyParts
	}
	if len(list) == 0 {
		return nil
	}
	if maxParts == 0 {
		return ErrTooManyParts
	}
	rem := dst.Limit - dst.Len()
	checkLen := func(s wtf8.String) bool {
		add := len(s)
		if add >= 3 && s[0] == 0xED {
			// A lone low surrogate can merge with a preceding lone high surrogate, saving 2 bytes.
			add -= 2
		}
		if add > rem {
			return false
		}
		rem -= add
		return true
	}
	checkParts := 0
	checkLit := func(s string) error {
		if s == "" {
			return nil
		}
		checkParts++
		if checkParts > maxParts {
			return ErrTooManyParts
		}
		//ekuma:bounded-wtf8 valid UTF-8 CLDR list literal
		if !checkLen(wtf8.String(s)) {
			return ErrOutputTooLong
		}
		return nil
	}
	checkElem := func(s wtf8.String) error {
		checkParts++
		if checkParts > maxParts {
			return ErrTooManyParts
		}
		if !checkLen(s) {
			return ErrOutputTooLong
		}
		return nil
	}
	parts := 0
	writeLit := func(s string) error {
		if s == "" {
			return nil
		}
		parts++
		if parts > maxParts {
			return ErrTooManyParts
		}
		//ekuma:bounded-wtf8 valid UTF-8 CLDR list literal
		if !dst.TryWriteString(poller, wtf8.String(s)) {
			return ErrOutputTooLong
		}
		return nil
	}
	writeElem := func(s wtf8.String) error {
		parts++
		if parts > maxParts {
			return ErrTooManyParts
		}
		if !dst.TryWriteString(poller, s) {
			return ErrOutputTooLong
		}
		return nil
	}
	switch len(list) {
	case 1:
		return writeElem(list[0])
	case 2:
		p, sp := f.contextualSplit(f.pair, f.pairSplit, list[1])
		if sp.ok {
			if err := checkLit(sp.pre); err != nil {
				return err
			}
			if err := checkElem(list[0]); err != nil {
				return err
			}
			if err := checkLit(sp.mid); err != nil {
				return err
			}
			if err := checkElem(list[1]); err != nil {
				return err
			}
			if err := checkLit(sp.post); err != nil {
				return err
			}
			if err := writeLit(sp.pre); err != nil {
				return err
			}
			if err := writeElem(list[0]); err != nil {
				return err
			}
			if err := writeLit(sp.mid); err != nil {
				return err
			}
			if err := writeElem(list[1]); err != nil {
				return err
			}
			return writeLit(sp.post)
		}
		deconstructed := deconstruct(p, []part{
			{
				Type:  "element",
				Value: list[0],
				Index: 0,
			},
		}, []part{
			{
				Type:  "element",
				Value: list[1],
				Index: 1,
			},
		})
		if len(deconstructed) > maxParts {
			return ErrTooManyParts
		}
		//ekuma:bounded-loop deconstructed 2-element CLDR pattern has at most a handful of parts
		for _, pt := range deconstructed {
			if !checkLen(pt.Value) {
				return ErrOutputTooLong
			}
		}
		//ekuma:bounded-loop deconstructed 2-element CLDR pattern has at most a handful of parts
		for _, pt := range deconstructed {
			if !dst.TryWriteString(poller, pt.Value) {
				return ErrOutputTooLong
			}
		}
		return nil
	}
	endPat, endSp := f.contextualSplit(f.end, f.endSplit, list[len(list)-1])
	if !f.startSplit.ok || !f.middleSplit.ok || !endSp.ok {
		return f.formatNestedTo(poller, dst, list, endPat, maxParts)
	}
	if len(list) > maxParts {
		return ErrTooManyParts
	}
	var pacer poll.Pacer
	defer pacer.Flush(poller)
	last := len(list) - 1
	// Pre-check part count and minimum byte length so oversized lists fail without allocating.
	for i := range last {
		pacer.Steps(poller, listPollWeight)
		var sp splitPat
		switch {
		case i == 0:
			sp = f.startSplit
		case i < last-1:
			sp = f.middleSplit
		default:
			sp = endSp
		}
		if err := checkLit(sp.pre); err != nil {
			return err
		}
		if err := checkElem(list[i]); err != nil {
			return err
		}
		if err := checkLit(sp.mid); err != nil {
			return err
		}
	}
	if err := checkElem(list[last]); err != nil {
		return err
	}
	if err := checkLit(endSp.post); err != nil {
		return err
	}
	if f.middleSplit.post != "" {
		for range len(list) - 3 {
			pacer.Steps(poller, listPollWeight)
			if err := checkLit(f.middleSplit.post); err != nil {
				return err
			}
		}
	}
	if err := checkLit(f.startSplit.post); err != nil {
		return err
	}
	for i := range last {
		pacer.Steps(poller, listPollWeight)
		var sp splitPat
		switch {
		case i == 0:
			sp = f.startSplit
		case i < last-1:
			sp = f.middleSplit
		default:
			sp = endSp
		}
		if err := writeLit(sp.pre); err != nil {
			return err
		}
		if err := writeElem(list[i]); err != nil {
			return err
		}
		if err := writeLit(sp.mid); err != nil {
			return err
		}
	}
	if err := writeElem(list[last]); err != nil {
		return err
	}
	if err := writeLit(endSp.post); err != nil {
		return err
	}
	if f.middleSplit.post != "" {
		for range len(list) - 3 {
			pacer.Steps(poller, listPollWeight)
			if err := writeLit(f.middleSplit.post); err != nil {
				return err
			}
		}
	}
	return writeLit(f.startSplit.post)
}

func (f *Formatter) formatNestedTo(poller poll.Poller, dst *wtf8.LimitedBuilder, list []wtf8.String, endPat string, maxParts int) error {
	var pacer poll.Pacer
	defer pacer.Flush(poller)
	startNP := parseNestedPattern(f.start)
	middleNP := parseNestedPattern(f.middle)
	endNP := parseNestedPattern(endPat)
	if startNP.multiOne || middleNP.multiOne || endNP.multiOne {
		parts, ok := f.formatNested(poller, list, endPat, maxParts)
		if !ok {
			return ErrTooManyParts
		}
		for _, pt := range parts {
			pacer.Steps(poller, listPollWeight)
			if !dst.TryWriteString(poller, pt.Value) {
				return ErrOutputTooLong
			}
		}
		return nil
	}
	parts := 0
	writePieces := func(pieces []nestedPiece, elem wtf8.String) error {
		//ekuma:bounded-loop writes pieces of a fixed CLDR list pattern (<= 3 pieces)
		for _, pc := range pieces {
			parts++
			if parts > maxParts {
				return ErrTooManyParts
			}
			var s wtf8.String
			if pc.elem {
				s = elem
			} else {
				//ekuma:bounded-wtf8 valid UTF-8 CLDR list literal
				s = wtf8.String(pc.lit)
			}
			if !dst.TryWriteString(poller, s) {
				return ErrOutputTooLong
			}
		}
		return nil
	}
	last := len(list) - 1
	patAt := func(i int) nestedPat {
		switch {
		case i == 0:
			return startNP
		case i < last-1:
			return middleNP
		}
		return endNP
	}
	depth := last
	for i := range last {
		pacer.Steps(poller, listPollWeight)
		np := patAt(i)
		if err := writePieces(np.before, list[i]); err != nil {
			return err
		}
		if !np.hasOne {
			depth = i
			break
		}
	}
	if depth == last {
		parts++
		if parts > maxParts {
			return ErrTooManyParts
		}
		if !dst.TryWriteString(poller, list[last]) {
			return ErrOutputTooLong
		}
	}
	for i := depth - 1; i >= 0; i-- {
		pacer.Steps(poller, listPollWeight)
		if err := writePieces(patAt(i).after, list[i]); err != nil {
			return err
		}
	}
	return nil
}

// FormatPartsTo streams formatted list parts to emit without materializing a slice,
// enforcing at most maxParts parts. For element parts, index >= 0 and lit is empty;
// for literal parts, index < 0 and lit is the literal text.
func (f *Formatter) FormatPartsTo(poller poll.Poller, list []wtf8.String, maxParts int, emit func(index int, lit wtf8.String)) error {
	if maxParts < 0 {
		return ErrTooManyParts
	}
	if len(list) == 0 {
		return nil
	}
	if maxParts == 0 {
		return ErrTooManyParts
	}
	parts := 0
	emitLit := func(s string) error {
		if s == "" {
			return nil
		}
		parts++
		if parts > maxParts {
			return ErrTooManyParts
		}
		//ekuma:bounded-wtf8 valid UTF-8 CLDR list literal
		emit(-1, wtf8.String(s))
		return nil
	}
	emitElem := func(index int) error {
		parts++
		if parts > maxParts {
			return ErrTooManyParts
		}
		emit(index, "")
		return nil
	}
	switch len(list) {
	case 1:
		return emitElem(0)
	case 2:
		p, sp := f.contextualSplit(f.pair, f.pairSplit, list[1])
		if sp.ok {
			if err := emitLit(sp.pre); err != nil {
				return err
			}
			if err := emitElem(0); err != nil {
				return err
			}
			if err := emitLit(sp.mid); err != nil {
				return err
			}
			if err := emitElem(1); err != nil {
				return err
			}
			return emitLit(sp.post)
		}
		deconstructed := deconstruct(p, []part{
			{
				Type:  "element",
				Value: list[0],
				Index: 0,
			},
		}, []part{
			{
				Type:  "element",
				Value: list[1],
				Index: 1,
			},
		})
		if len(deconstructed) > maxParts {
			return ErrTooManyParts
		}
		//ekuma:bounded-loop deconstructed 2-element CLDR pattern has at most a handful of parts
		for _, pt := range deconstructed {
			if pt.Type == "element" {
				emit(pt.Index, "")
			} else {
				emit(-1, pt.Value)
			}
		}
		return nil
	}
	endPat, endSp := f.contextualSplit(f.end, f.endSplit, list[len(list)-1])
	if !f.startSplit.ok || !f.middleSplit.ok || !endSp.ok {
		return f.formatNestedPartsTo(poller, list, endPat, maxParts, emit)
	}
	if len(list) > maxParts {
		return ErrTooManyParts
	}
	var pacer poll.Pacer
	defer pacer.Flush(poller)
	last := len(list) - 1
	for i := range last {
		pacer.Steps(poller, listPollWeight)
		var sp splitPat
		switch {
		case i == 0:
			sp = f.startSplit
		case i < last-1:
			sp = f.middleSplit
		default:
			sp = endSp
		}
		if err := emitLit(sp.pre); err != nil {
			return err
		}
		if err := emitElem(i); err != nil {
			return err
		}
		if err := emitLit(sp.mid); err != nil {
			return err
		}
	}
	if err := emitElem(last); err != nil {
		return err
	}
	if err := emitLit(endSp.post); err != nil {
		return err
	}
	if f.middleSplit.post != "" {
		for range len(list) - 3 {
			pacer.Steps(poller, listPollWeight)
			if err := emitLit(f.middleSplit.post); err != nil {
				return err
			}
		}
	}
	return emitLit(f.startSplit.post)
}

func (f *Formatter) formatNestedPartsTo(poller poll.Poller, list []wtf8.String, endPat string, maxParts int, emit func(index int, lit wtf8.String)) error {
	var pacer poll.Pacer
	defer pacer.Flush(poller)
	startNP := parseNestedPattern(f.start)
	middleNP := parseNestedPattern(f.middle)
	endNP := parseNestedPattern(endPat)
	if startNP.multiOne || middleNP.multiOne || endNP.multiOne {
		parts, ok := f.formatNested(poller, list, endPat, maxParts)
		if !ok {
			return ErrTooManyParts
		}
		for _, pt := range parts {
			pacer.Steps(poller, listPollWeight)
			if pt.Type == "element" {
				emit(pt.Index, "")
			} else {
				emit(-1, pt.Value)
			}
		}
		return nil
	}
	parts := 0
	emitPieces := func(pieces []nestedPiece, index int) error {
		//ekuma:bounded-loop emits pieces of a fixed CLDR list pattern (<= 3 pieces)
		for _, pc := range pieces {
			parts++
			if parts > maxParts {
				return ErrTooManyParts
			}
			if pc.elem {
				emit(index, "")
			} else {
				//ekuma:bounded-wtf8 valid UTF-8 CLDR list literal
				emit(-1, wtf8.String(pc.lit))
			}
		}
		return nil
	}
	last := len(list) - 1
	patAt := func(i int) nestedPat {
		switch {
		case i == 0:
			return startNP
		case i < last-1:
			return middleNP
		}
		return endNP
	}
	depth := last
	for i := range last {
		pacer.Steps(poller, listPollWeight)
		np := patAt(i)
		if err := emitPieces(np.before, i); err != nil {
			return err
		}
		if !np.hasOne {
			depth = i
			break
		}
	}
	if depth == last {
		parts++
		if parts > maxParts {
			return ErrTooManyParts
		}
		emit(last, "")
	}
	for i := depth - 1; i >= 0; i-- {
		pacer.Steps(poller, listPollWeight)
		if err := emitPieces(patAt(i).after, i); err != nil {
			return err
		}
	}
	return nil
}

func appendPart(poller poll.Poller, parts []part, pt part) []part {
	if len(parts) == cap(parts) {
		poll.BeforeAllocFor[part](poller, max(1, cap(parts)*2))
	}
	return append(parts, pt)
}

func initialPartsCap(n int) int {
	// Most patterns emit an element and a separator per item.
	if n > maxInitialPartsCap {
		return 2 * maxInitialPartsCap
	}
	return 2*n - 1
}

// Format implements CreatePartsFromList, calling poller periodically over long lists.
func (f *Formatter) Format(poller poll.Poller, list []wtf8.String) []part {
	parts, _ := f.FormatLimited(poller, list, math.MaxInt)
	return parts
}

// FormatLimited is [Formatter.Format] bounded to at most maxParts parts.
// It reports false when maxParts is exceeded.
func (f *Formatter) FormatLimited(poller poll.Poller, list []wtf8.String, maxParts int) ([]part, bool) {
	if maxParts < 0 {
		return nil, false
	}
	if len(list) == 0 {
		return nil, true
	}
	if maxParts == 0 {
		return nil, false
	}
	switch len(list) {
	case 1:
		return []part{
			{
				Type:  "element",
				Value: list[0],
				Index: 0,
			},
		}, true
	case 2:
		p, sp := f.contextualSplit(f.pair, f.pairSplit, list[1])
		var parts []part
		if sp.ok {
			parts = make([]part, 0, 5)
			parts = appendLiteral(poller, parts, sp.pre)
			parts = append(parts, part{
				Type:  "element",
				Value: list[0],
				Index: 0,
			})
			parts = appendLiteral(poller, parts, sp.mid)
			parts = append(parts, part{
				Type:  "element",
				Value: list[1],
				Index: 1,
			})
			parts = appendLiteral(poller, parts, sp.post)
		} else {
			parts = deconstruct(p, []part{
				{
					Type:  "element",
					Value: list[0],
					Index: 0,
				},
			}, []part{
				{
					Type:  "element",
					Value: list[1],
					Index: 1,
				},
			})
		}
		if len(parts) > maxParts {
			return nil, false
		}
		return parts, true
	}
	endPat, endSp := f.contextualSplit(f.end, f.endSplit, list[len(list)-1])
	// Each pattern nests the parts of the elements after i in its {1}. When {0} comes first in
	// every pattern, the parts are written from the front, and the ends of the patterns after
	// the last element.
	if !f.startSplit.ok || !f.middleSplit.ok || !endSp.ok {
		return f.formatNested(poller, list, endPat, maxParts)
	}
	if len(list) > maxParts {
		return nil, false
	}
	capHint := min(initialPartsCap(len(list)), maxParts)
	parts := poll.MakeSliceCap[part](poller, 0, capHint)
	var pacer poll.Pacer
	defer pacer.Flush(poller)
	last := len(list) - 1
	for i := range last {
		pacer.Steps(poller, listPollWeight)
		var sp splitPat
		switch {
		case i == 0:
			sp = f.startSplit
		case i < last-1:
			sp = f.middleSplit
		default:
			sp = endSp
		}
		parts = appendLiteral(poller, parts, sp.pre)
		parts = appendPart(poller, parts, part{
			Type:  "element",
			Value: list[i],
			Index: i,
		})
		parts = appendLiteral(poller, parts, sp.mid)
		if len(parts) > maxParts {
			return nil, false
		}
	}
	parts = appendPart(poller, parts, part{
		Type:  "element",
		Value: list[last],
		Index: last,
	})
	parts = appendLiteral(poller, parts, endSp.post)
	if len(parts) > maxParts {
		return nil, false
	}
	if f.middleSplit.post != "" {
		for range len(list) - 3 {
			pacer.Steps(poller, listPollWeight)
			parts = appendLiteral(poller, parts, f.middleSplit.post)
			if len(parts) > maxParts {
				return nil, false
			}
		}
	}
	parts = appendLiteral(poller, parts, f.startSplit.post)
	if len(parts) > maxParts {
		return nil, false
	}
	return parts, true
}

type nestedPiece struct {
	elem bool
	lit  string
}

type nestedPat struct {
	before   []nestedPiece
	after    []nestedPiece
	hasOne   bool
	multiOne bool
}

// nextPlaceable returns the index of the first "{0}" or "{1}" in p and its digit ('0' or '1'),
// or (-1, 0) if p contains neither.
func nextPlaceable(p string) (int, byte) {
	//ekuma:bounded-loop scans fixed CLDR list pattern string
	for off := 0; off < len(p); {
		//ekuma:bounded-stdlib operates on short CLDR list pattern
		rel := strings.IndexByte(p[off:], '{')
		if rel < 0 {
			return -1, 0
		}
		i := off + rel
		if i+2 < len(p) && p[i+2] == '}' && (p[i+1] == '0' || p[i+1] == '1') {
			return i, p[i+1]
		}
		off = i + 1
	}
	return -1, 0
}

func parseNestedPattern(p string) nestedPat {
	var np nestedPat
	//ekuma:bounded-loop parses fixed CLDR list pattern string
	for p != "" {
		i, which := nextPlaceable(p)
		if i < 0 {
			if np.hasOne {
				np.after = append(np.after, nestedPiece{lit: p})
			} else {
				np.before = append(np.before, nestedPiece{lit: p})
			}
			break
		}
		if i > 0 {
			if np.hasOne {
				np.after = append(np.after, nestedPiece{lit: p[:i]})
			} else {
				np.before = append(np.before, nestedPiece{lit: p[:i]})
			}
		}
		if which == '0' {
			if np.hasOne {
				np.after = append(np.after, nestedPiece{elem: true})
			} else {
				np.before = append(np.before, nestedPiece{elem: true})
			}
		} else {
			if np.hasOne {
				np.multiOne = true
				return np
			}
			np.hasOne = true
		}
		p = p[i+3:]
	}
	return np
}

func appendNestedPieces(poller poll.Poller, out []part, pieces []nestedPiece, elem wtf8.String, index int) []part {
	//ekuma:bounded-loop appends pieces of a fixed CLDR list pattern (<= 3 pieces)
	for _, pc := range pieces {
		if pc.elem {
			out = appendPart(poller, out, part{
				Type:  "element",
				Value: elem,
				Index: index,
			})
		} else {
			out = appendPart(poller, out, part{
				Type: "literal",
				//ekuma:bounded-wtf8 valid UTF-8 CLDR list literal
				Value: wtf8.String(pc.lit),
				Index: -1,
			})
		}
	}
	return out
}

// formatNested is Format for arbitrary patterns, using endPat for the final pair.
func (f *Formatter) formatNested(poller poll.Poller, list []wtf8.String, endPat string, maxParts int) ([]part, bool) {
	if maxParts < 0 {
		return nil, false
	}
	var pacer poll.Pacer
	defer pacer.Flush(poller)
	startNP := parseNestedPattern(f.start)
	middleNP := parseNestedPattern(f.middle)
	endNP := parseNestedPattern(endPat)
	if startNP.multiOne || middleNP.multiOne || endNP.multiOne {
		pattern := func(i int) string {
			switch {
			case i == 0:
				return f.start
			case i < len(list)-2:
				return f.middle
			}
			return endPat
		}
		parts := []part{
			{
				Type:  "element",
				Value: list[len(list)-1],
				Index: len(list) - 1,
			},
		}
		if len(parts) > maxParts {
			return nil, false
		}
		for i := len(list) - 2; i >= 0; i-- {
			pacer.Steps(poller, listPollWeight)
			parts = deconstruct(pattern(i), []part{
				{
					Type:  "element",
					Value: list[i],
					Index: i,
				},
			}, parts)
			if len(parts) > maxParts {
				return nil, false
			}
		}
		return parts, true
	}
	last := len(list) - 1
	patAt := func(i int) nestedPat {
		switch {
		case i == 0:
			return startNP
		case i < last-1:
			return middleNP
		}
		return endNP
	}
	capHint := min(initialPartsCap(len(list)), maxParts)
	parts := poll.MakeSliceCap[part](poller, 0, capHint)
	depth := last
	for i := range last {
		pacer.Steps(poller, listPollWeight)
		np := patAt(i)
		parts = appendNestedPieces(poller, parts, np.before, list[i], i)
		if len(parts) > maxParts {
			return nil, false
		}
		if !np.hasOne {
			depth = i
			break
		}
	}
	if depth == last {
		parts = appendPart(poller, parts, part{
			Type:  "element",
			Value: list[last],
			Index: last,
		})
		if len(parts) > maxParts {
			return nil, false
		}
	}
	for i := depth - 1; i >= 0; i-- {
		pacer.Steps(poller, listPollWeight)
		parts = appendNestedPieces(poller, parts, patAt(i).after, list[i], i)
		if len(parts) > maxParts {
			return nil, false
		}
	}
	return parts, true
}

// makeSplitPattern splits the pattern p into the text before {0}, between {0} and {1}, and after
// {1}. It sets ok on the result when p has {0} followed by {1} and no other "{".
func makeSplitPattern(p string) splitPat {
	//ekuma:bounded-stdlib p is a CLDR list pattern
	pre, rest, ok := strings.Cut(p, "{0}")
	//ekuma:bounded-stdlib operates on short CLDR list pattern
	if !ok || strings.Contains(pre, "{") {
		return splitPat{}
	}
	//ekuma:bounded-stdlib rest is a CLDR list pattern suffix
	mid, post, ok := strings.Cut(rest, "{1}")
	//ekuma:bounded-stdlib operates on short CLDR list pattern
	if !ok || strings.Contains(mid, "{") || strings.Contains(post, "{") {
		return splitPat{}
	}
	return splitPat{pre: pre, mid: mid, post: post, ok: true}
}

// appendLiteral appends a literal part of s to parts unless s is empty.
func appendLiteral(poller poll.Poller, parts []part, s string) []part {
	if s == "" {
		return parts
	}
	return appendPart(poller, parts, part{
		Type: "literal",
		//ekuma:bounded-wtf8 valid UTF-8 CLDR list literal
		Value: wtf8.String(s),
		Index: -1,
	})
}

// contextualSplit returns the pattern p and its pre-split form sp, changed for next, the element
// after the conjunction, as ICU's ListFormatter does: the Spanish "{0} y {1}" and "{0} o {1}"
// become "{0} e {1}" and "{0} u {1}" as [changesToE] and [changesToU] report, and the Hebrew
// "{0} ו{1}" becomes "{0} ו-{1}" when next starts with a character outside the Hebrew script.
func (f *Formatter) contextualSplit(p string, sp splitPat, next wtf8.String) (string, splitPat) {
	switch {
	case f.language == "es" && p == "{0} y {1}" && changesToE(next):
		return "{0} e {1}", splitPat{mid: " e ", ok: true}
	case f.language == "es" && p == "{0} o {1}" && changesToU(next):
		return "{0} u {1}", splitPat{mid: " u ", ok: true}
	case f.language == "he" && p == "{0} ו{1}" && next != "":
		if r, _ := wtf8.DecodeRune(next); !regexp.HasScript(f.ver, "Hebrew", r) {
			return "{0} ו-{1}", splitPat{mid: " ו-", ok: true}
		}
	}
	return p, sp
}

func asciiLower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// changesToE reports whether the Spanish "y" becomes "e" before s: s starts with ASCII "i", or
// with ASCII "hi" not followed by ASCII "a" or "e", ignoring case. Matching ICU's Spanish
// ListFormatter rules intentionally inspects only ASCII letters; accented forms such as "í" or
// "hí" do not match.
func changesToE(s wtf8.String) bool {
	if len(s) == 0 {
		return false
	}
	c0 := asciiLower(s[0])
	if c0 == 'i' {
		return true
	}
	if c0 != 'h' || len(s) < 2 || asciiLower(s[1]) != 'i' {
		return false
	}
	if len(s) >= 3 {
		c2 := asciiLower(s[2])
		if c2 == 'a' || c2 == 'e' {
			return false
		}
	}
	return true
}

// changesToU reports whether the Spanish "o" becomes "u" before s: s starts with ASCII "o",
// "ho" or "8", ignoring case, or is "11" or starts with "11 ". Matching ICU's Spanish
// ListFormatter rules intentionally inspects only ASCII letters (not "ó" or "hó") and requires
// exact "11" or an ASCII space after "11" (so inputs like "11." and "11.2" keep "o", as ICU's
// TestContextual expects).
func changesToU(s wtf8.String) bool {
	if len(s) == 0 {
		return false
	}
	c0 := asciiLower(s[0])
	if c0 == 'o' || c0 == '8' {
		return true
	}
	if c0 == 'h' && len(s) >= 2 && asciiLower(s[1]) == 'o' {
		return true
	}
	return s == "11" || len(s) >= 3 && s[:3] == "11 "
}

// deconstruct implements DeconstructPattern for a pattern with the placeables {0} and {1}.
func deconstruct(p string, first, second []part) []part {
	var out []part
	//ekuma:bounded-loop deconstructs fixed CLDR list pattern string
	for p != "" {
		i, which := nextPlaceable(p)
		if i < 0 {
			out = append(out, part{
				Type: "literal",
				//ekuma:bounded-wtf8 valid UTF-8 CLDR list literal
				Value: wtf8.String(p),
				Index: -1,
			})
			break
		}
		if i > 0 {
			out = append(out, part{
				Type: "literal",
				//ekuma:bounded-wtf8 valid UTF-8 CLDR list literal
				Value: wtf8.String(p[:i]),
				Index: -1,
			})
		}
		if which == '0' {
			out = poll.AppendSlice(poll.Bounded, out, first...)
		} else {
			out = poll.AppendSlice(poll.Bounded, out, second...)
		}
		p = p[i+3:]
	}
	return out
}

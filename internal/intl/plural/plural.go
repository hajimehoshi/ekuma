// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

// Package plural implements the plural rules of the Unicode Common Locale Data Repository.
package plural

import (
	"strconv"
	"strings"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
)

// categoryOrder are the plural categories in the order of ECMA-402.
var categoryOrder = []string{"zero", "one", "two", "few", "many", "other"}

// lookup returns the data of m for the CLDR locale l: that of l, one of its ancestors
// other than the root locale, its language, or the root locale.
func lookup(m cldr.Map, l locale.CLDR) (string, bool) {
	for p, ok := l, true; ok && p != "und"; p, ok = locale.Parent(p) {
		if v, ok := m.Lookup(string(p)); ok {
			return v, true
		}
	}
	lang, _, _ := strings.Cut(string(l), "-")
	if v, ok := m.Lookup(lang); ok {
		return v, true
	}
	return m.Lookup("und")
}

// rule is the condition of a plural category.
type rule struct {
	category string
	cond     orCondition
}

type orCondition []andCondition

type andCondition []relation

type relation struct {
	operand byte
	mod     int64
	negate  bool
	ranges  [][2]int64
}

type ruleKey struct {
	locale  locale.CLDR
	ordinal bool
}

var ruleCache sync.Map

// rules returns the rules of the CLDR locale l.
func rules(l locale.CLDR, ordinal bool) []rule {
	k := ruleKey{
		locale:  l,
		ordinal: ordinal,
	}
	if v, ok := ruleCache.Load(k); ok {
		return v.([]rule)
	}
	m := cldr.PluralRules
	if ordinal {
		m = cldr.OrdinalRules
	}
	var rs []rule
	if s, ok := lookup(m, l); ok && s != "" {
		for r := range strings.SplitSeq(s, ";") {
			c, cond, _ := strings.Cut(r, ":")
			rs = append(rs, rule{
				category: c,
				cond:     parseCondition(cond),
			})
		}
	}
	ruleCache.Store(k, rs)
	return rs
}

// parseCondition parses a condition of the plural rule syntax of UTS 35.
func parseCondition(s string) orCondition {
	var or orCondition
	for a := range strings.SplitSeq(s, " or ") {
		var and andCondition
		for r := range strings.SplitSeq(a, " and ") {
			and = append(and, parseRelation(strings.TrimSpace(r)))
		}
		or = append(or, and)
	}
	return or
}

func parseRelation(s string) relation {
	var r relation
	op, list, ok := strings.Cut(s, "!=")
	if ok {
		r.negate = true
	} else {
		op, list, _ = strings.Cut(s, "=")
	}
	op = strings.TrimSpace(op)
	r.operand = op[0]
	if _, m, ok := strings.Cut(op, "%"); ok {
		r.mod, _ = strconv.ParseInt(strings.TrimSpace(m), 10, 64)
	}
	for item := range strings.SplitSeq(strings.TrimSpace(list), ",") {
		lo, hi, ok := strings.Cut(strings.TrimSpace(item), "..")
		if !ok {
			hi = lo
		}
		l, _ := strconv.ParseInt(lo, 10, 64)
		h, _ := strconv.ParseInt(hi, 10, 64)
		r.ranges = append(r.ranges, [2]int64{l, h})
	}
	return r
}

// operands are the operands of a number for plural rules.
type operands struct {
	// i are the integer digits.
	i string
	// f are the visible fraction digits.
	f string
	// e is the exponent of compact decimal notation.
	e int
}

const pollStep = 1 << 16

func indexDot(s string, poll func()) int {
	if poll == nil || len(s) <= pollStep {
		return strings.IndexByte(s, '.')
	}
	for i := 0; i < len(s); i += pollStep {
		if i > 0 {
			poll()
		}
		end := min(i+pollStep, len(s))
		if k := strings.IndexByte(s[i:end], '.'); k >= 0 {
			return i + k
		}
	}
	return -1
}

func trimLeftZeros(s string, poll func()) string {
	if poll == nil || len(s) <= pollStep {
		return strings.TrimLeft(s, "0")
	}
	i := 0
	for {
		end := min(len(s), i+pollStep)
		for i < end && s[i] == '0' {
			i++
		}
		if i < end || i == len(s) {
			return s[i:]
		}
		poll()
	}
}

func trimRightZeros(s string, poll func()) string {
	if poll == nil || len(s) <= pollStep {
		return strings.TrimRight(s, "0")
	}
	i := len(s)
	for {
		start := max(0, i-pollStep)
		for i > start && s[i-1] == '0' {
			i--
		}
		if i > start || i == 0 {
			return s[:i]
		}
		poll()
	}
}

func newOperands(s string, e int, poll func()) operands {
	var i, f string
	if dot := indexDot(s, poll); dot >= 0 {
		i, f = s[:dot], s[dot+1:]
	} else {
		i = s
	}
	i = trimLeftZeros(i, poll)
	if i == "" {
		i = "0"
	}
	return operands{
		i: i,
		f: f,
		e: e,
	}
}

// value returns the value of the operand op as decimal digits, and reports whether the value
// has a fraction that is not zero.
func (o operands) value(op byte, poll func()) (string, bool) {
	switch op {
	case 'n':
		return o.i, trimLeftZeros(o.f, poll) != ""
	case 'i':
		return o.i, false
	case 'v':
		return strconv.Itoa(len(o.f)), false
	case 'w':
		return strconv.Itoa(len(trimRightZeros(o.f, poll))), false
	case 'f':
		return o.f, false
	case 't':
		return trimRightZeros(o.f, poll), false
	case 'c', 'e':
		return strconv.Itoa(o.e), false
	}
	return "0", false
}

func (r relation) matches(o operands, poll func()) bool {
	digits, frac := o.value(r.operand, poll)
	var v int64
	huge := false
	if r.mod > 0 {
		d := digits
		switch r.mod {
		case 10:
			if len(d) > 1 {
				d = d[len(d)-1:]
			}
		case 100:
			if len(d) > 2 {
				d = d[len(d)-2:]
			}
		case 1000:
			if len(d) > 3 {
				d = d[len(d)-3:]
			}
		case 1000000:
			if len(d) > 6 {
				d = d[len(d)-6:]
			}
		}
		for i := range len(d) {
			if poll != nil && i&(pollStep-1) == pollStep-1 {
				poll()
			}
			v = (v*10 + int64(d[i]-'0')) % r.mod
		}
	} else {
		digits = trimLeftZeros(digits, poll)
		if len(digits) > 18 {
			huge = true
		} else {
			v, _ = strconv.ParseInt("0"+digits, 10, 64)
		}
	}
	in := false
	if !frac && !huge {
		for _, rg := range r.ranges {
			if rg[0] <= v && v <= rg[1] {
				in = true
				break
			}
		}
	}
	return in != r.negate
}

func (c orCondition) matches(o operands, poll func()) bool {
	for _, and := range c {
		ok := true
		for _, r := range and {
			if !r.matches(o, poll) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// Select returns the plural category of the number s in the CLDR locale l. s is a
// non-negative decimal string of ASCII digits with an optional full stop, and e is the
// exponent of compact decimal notation that s was formatted with, 0 for other notations.
// ordinal selects the ordinal rules instead of the cardinal rules.
func Select(l locale.CLDR, ordinal bool, s string, e int) string {
	return SelectPolled(l, ordinal, s, e, nil)
}

// SelectPolled is [Select] that calls poll, which may be nil, periodically for long inputs.
func SelectPolled(l locale.CLDR, ordinal bool, s string, e int, poll func()) string {
	o := newOperands(s, e, poll)
	for _, r := range rules(l, ordinal) {
		if r.cond.matches(o, poll) {
			return r.category
		}
	}
	return "other"
}

// Categories returns the plural categories of the CLDR locale l in the order "zero",
// "one", "two", "few", "many", "other".
func Categories(l locale.CLDR, ordinal bool) []string {
	rs := rules(l, ordinal)
	var out []string
	for _, c := range categoryOrder {
		if c == "other" {
			out = append(out, c)
			continue
		}
		for _, r := range rs {
			if r.category == c {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

var rangeCache sync.Map

func categoryIndex(c string) int {
	switch c {
	case "zero":
		return 0
	case "one":
		return 1
	case "two":
		return 2
	case "few":
		return 3
	case "many":
		return 4
	case "other":
		return 5
	}
	return -1
}

// rangeTable returns the cached plural range lookup table for the CLDR locale l, or nil if
// the locale has no plural range data.
func rangeTable(l locale.CLDR) *[6][6]string {
	if v, ok := rangeCache.Load(l); ok {
		return v.(*[6][6]string)
	}
	var tbl *[6][6]string
	if s, ok := lookup(cldr.PluralRanges, l); ok && s != "" {
		t := new([6][6]string)
		for r := range strings.SplitSeq(s, ";") {
			a, rest, ok1 := strings.Cut(r, " ")
			if !ok1 {
				continue
			}
			b, val, ok2 := strings.Cut(rest, " ")
			if !ok2 {
				continue
			}
			ai, bi := categoryIndex(a), categoryIndex(b)
			if ai >= 0 && bi >= 0 && t[ai][bi] == "" {
				t[ai][bi] = val
			}
		}
		tbl = t
	}
	rangeCache.Store(l, tbl)
	return tbl
}

// SelectRange returns the plural category of a range from a number of the category start
// to one of the category end in the CLDR locale l.
func SelectRange(l locale.CLDR, start, end string) string {
	tbl := rangeTable(l)
	if tbl == nil {
		return "other"
	}
	ai, bi := categoryIndex(start), categoryIndex(end)
	if ai < 0 || bi < 0 {
		return "other"
	}
	if v := tbl[ai][bi]; v != "" {
		return v
	}
	return "other"
}

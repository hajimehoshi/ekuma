// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package xstrings

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	"github.com/hajimehoshi/ekuma/internal/xerrors"
)

// pollRunes is the number of characters that a case mapping reads between two calls of its poll
// function.
const pollRunes = 1 << 14

//go:generate go run gencase.go

// A caseRange maps every stride-th rune from lo through hi.
type caseRange struct {
	lo, hi    rune
	stride    rune
	delta     rune
	expansion string
}

type caseTable []caseRange

type caseDelta struct {
	upper         caseTable
	lower         caseTable
	cased         []rune
	caseIgnorable []rune
}

type caseVersionTables struct {
	upper         caseTable
	lower         caseTable
	cased         []rune
	caseIgnorable []rune
}

var (
	latestCaseTables = caseVersionTables{
		upper:         upperCaseRanges,
		lower:         lowerCaseRanges,
		cased:         casedBounds,
		caseIgnorable: caseIgnorableBounds,
	}
	caseTablesOnce [unicodeversion.Count]sync.Once
	caseTables     [unicodeversion.Count]caseVersionTables
)

func caseTablesFor(ver unicodeversion.Version) *caseVersionTables {
	if ver == unicodeversion.Latest() {
		return &latestCaseTables
	}
	if !ver.Valid() {
		panic(&xerrors.InternalError{
			Op:  "xstrings",
			Err: fmt.Errorf("%w: %s", unicodeversion.ErrUnsupported, ver),
		})
	}
	caseTablesOnce[ver].Do(func() {
		d := &caseVersionDeltas[ver]
		caseTables[ver] = caseVersionTables{
			upper:         applyCaseDelta(upperCaseRanges, d.upper),
			lower:         applyCaseDelta(lowerCaseRanges, d.lower),
			cased:         xorBounds(casedBounds, d.cased),
			caseIgnorable: xorBounds(caseIgnorableBounds, d.caseIgnorable),
		}
	})
	return &caseTables[ver]
}

type caseCursor struct {
	ranges caseTable
	i      int
	r      rune
}

func newCaseCursor(ranges caseTable) caseCursor {
	var r rune
	if len(ranges) > 0 {
		r = ranges[0].lo
	}
	return caseCursor{
		ranges: ranges,
		r:      r,
	}
}

func (c *caseCursor) ok() bool {
	return c.i < len(c.ranges)
}

func (c *caseCursor) cur() (rune, rune, string) {
	m := &c.ranges[c.i]
	return c.r, m.delta, m.expansion
}

func (c *caseCursor) next() {
	m := &c.ranges[c.i]
	c.r += m.stride
	if c.r > m.hi {
		c.i++
		if c.i < len(c.ranges) {
			c.r = c.ranges[c.i].lo
		}
	}
}

func appendCaseEntry(out caseTable, r, delta rune, expansion string) caseTable {
	if expansion != "" {
		return append(out, caseRange{
			lo:        r,
			hi:        r,
			stride:    1,
			expansion: expansion,
		})
	}
	if len(out) > 0 {
		last := &out[len(out)-1]
		if last.expansion == "" && last.delta == delta {
			step := r - last.hi
			if step <= 2 && (last.hi == last.lo || step == last.stride) {
				last.hi = r
				last.stride = step
				return out
			}
		}
	}
	return append(out, caseRange{
		lo:     r,
		hi:     r,
		stride: 1,
		delta:  delta,
	})
}

func applyCaseDelta(base, delta caseTable) caseTable {
	if len(delta) == 0 {
		return base
	}
	out := make(caseTable, 0, len(base)+len(delta))
	bc := newCaseCursor(base)
	dc := newCaseCursor(delta)
	for bc.ok() || dc.ok() {
		switch {
		case !dc.ok() || bc.ok() && bc.r < dc.r:
			r, d, exp := bc.cur()
			out = appendCaseEntry(out, r, d, exp)
			bc.next()
		case !bc.ok() || dc.r < bc.r:
			r, d, exp := dc.cur()
			if d != 0 || exp != "" {
				out = appendCaseEntry(out, r, d, exp)
			}
			dc.next()
		default:
			r, d, exp := dc.cur()
			if d != 0 || exp != "" {
				out = appendCaseEntry(out, r, d, exp)
			}
			bc.next()
			dc.next()
		}
	}
	return out
}

func xorBounds(a, b []rune) []rune {
	if len(b) == 0 {
		return a
	}
	out := make([]rune, 0, len(a)+len(b))
	var i, j int
	for i < len(a) && j < len(b) {
		switch {
		case a[i] < b[j]:
			out = append(out, a[i])
			i++
		case b[j] < a[i]:
			out = append(out, b[j])
			j++
		default:
			i++
			j++
		}
	}
	out = append(out, a[i:]...)
	out = append(out, b[j:]...)
	return out
}

func (ranges caseTable) lookup(r rune) *caseRange {
	i := sort.Search(len(ranges), func(i int) bool { return ranges[i].hi >= r })
	if i == len(ranges) {
		return nil
	}
	m := &ranges[i]
	if r < m.lo || (r-m.lo)%m.stride != 0 {
		return nil
	}
	return m
}

// ToUpperCase returns the full default uppercase mapping of a valid UTF-8 string.
func ToUpperCase(poller poll.Poller, s string) string {
	return ToUpperCaseVersion(poller, unicodeversion.Default(), s)
}

// ToUpperCaseVersion returns the full default uppercase mapping of a valid UTF-8 string
// for the given Unicode version.
func ToUpperCaseVersion(poller poll.Poller, ver unicodeversion.Version, s string) string {
	return mapCase(poller, caseTablesFor(ver), s, 0, len(s), true).Str
}

// ToUpperCaseBacked is [ToUpperCase] returning a BackedString with the output's backing size.
func ToUpperCaseBacked(poller poll.Poller, s string) wtf8.BackedString {
	return ToUpperCaseBackedVersion(poller, unicodeversion.Default(), s)
}

// ToUpperCaseBackedVersion is [ToUpperCaseVersion] returning a BackedString with the output's
// backing size.
func ToUpperCaseBackedVersion(poller poll.Poller, ver unicodeversion.Version, s string) wtf8.BackedString {
	return mapCase(poller, caseTablesFor(ver), s, 0, len(s), true)
}

// ToLowerCase maps s[start:end] to full default lowercase in the context of s.
// s must be valid UTF-8 and both offsets must be rune boundaries.
// A non-nil poller may interrupt a long mapping.
func ToLowerCase(poller poll.Poller, s string, start, end int) string {
	return ToLowerCaseVersion(poller, unicodeversion.Default(), s, start, end)
}

// ToLowerCaseVersion maps s[start:end] to full default lowercase in the context of s
// for the given Unicode version.
func ToLowerCaseVersion(poller poll.Poller, ver unicodeversion.Version, s string, start, end int) string {
	return mapCase(poller, caseTablesFor(ver), s, start, end, false).Str
}

// ToLowerCaseBacked is [ToLowerCase] returning a BackedString with the output's backing size.
func ToLowerCaseBacked(poller poll.Poller, s string, start, end int) wtf8.BackedString {
	return ToLowerCaseBackedVersion(poller, unicodeversion.Default(), s, start, end)
}

// ToLowerCaseBackedVersion is [ToLowerCaseVersion] returning a BackedString with the output's
// backing size.
func ToLowerCaseBackedVersion(poller poll.Poller, ver unicodeversion.Version, s string, start, end int) wtf8.BackedString {
	return mapCase(poller, caseTablesFor(ver), s, start, end, false)
}

func mapCase(poller poll.Poller, tables *caseVersionTables, s string, start, end int, upper bool) wtf8.BackedString {
	ranges := tables.lower
	if upper {
		ranges = tables.upper
	}
	var b strings.Builder
	copied := start
	var n int
	for k, r := range s[start:end] {
		if n++; poller != nil && n%pollRunes == 0 {
			poller.Poll()
		}
		if r < utf8.RuneSelf {
			var mapped byte
			if upper {
				if r >= 'a' && r <= 'z' {
					mapped = byte(r - ('a' - 'A'))
				} else {
					continue
				}
			} else {
				if r >= 'A' && r <= 'Z' {
					mapped = byte(r + ('a' - 'A'))
				} else {
					continue
				}
			}
			i := start + k
			if b.Cap() == 0 {
				b.Grow(min(end-start, pollRunes))
			}
			//ekuma:bounded-stdlib pre-allocates builder capped by MaxStringLength inside polled loop
			b.WriteString(s[copied:i])
			b.WriteByte(mapped)
			copied = i + 1
			continue
		}
		m := ranges.lookup(r)
		if m == nil {
			continue
		}
		i := start + k
		if b.Cap() == 0 {
			b.Grow(min(end-start, pollRunes))
		}
		//ekuma:bounded-stdlib pre-allocates builder capped by MaxStringLength inside polled loop
		b.WriteString(s[copied:i])
		switch {
		case !upper && r == 'Σ' && isFinalSigma(poller, tables, s, i):
			b.WriteRune('ς')
		case m.expansion != "":
			//ekuma:bounded-stdlib pre-allocates builder capped by MaxStringLength inside polled loop
			b.WriteString(m.expansion)
		default:
			b.WriteRune(r + m.delta)
		}
		copied = i + utf8.RuneLen(r)
	}
	if copied == start {
		return wtf8.OwnedBackedString(s[start:end])
	}
	//ekuma:bounded-stdlib pre-allocates builder capped by MaxStringLength inside polled loop
	b.WriteString(s[copied:end])
	return wtf8.FromBuilder(poller, &b)
}

// isFinalSigma reports whether the character at byte offset i of s satisfies the Final_Sigma
// casing context. poller is as for [ToLowerCase].
func isFinalSigma(poller poll.Poller, tables *caseVersionTables, s string, i int) bool {
	_, size := utf8.DecodeRuneInString(s[i:])
	return endsWithCasedLetter(poller, tables, s[:i]) && !startsWithCasedLetter(poller, tables, s[i+size:])
}

// EndsWithCasedLetter reports whether s ends in a cased letter after ignoring trailing
// case-ignorable characters. poller is as for [ToLowerCase].
func EndsWithCasedLetter(poller poll.Poller, s string) bool {
	return EndsWithCasedLetterVersion(poller, unicodeversion.Default(), s)
}

// EndsWithCasedLetterVersion reports whether s ends in a cased letter after ignoring trailing
// case-ignorable characters for the given Unicode version.
func EndsWithCasedLetterVersion(poller poll.Poller, ver unicodeversion.Version, s string) bool {
	return endsWithCasedLetter(poller, caseTablesFor(ver), s)
}

func endsWithCasedLetter(poller poll.Poller, tables *caseVersionTables, s string) bool {
	// A character that is both cased and case-ignorable counts as case-ignorable.
	var n int
	for len(s) > 0 {
		if n++; n%pollRunes == 0 && poller != nil {
			poller.Poll()
		}
		r, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
		if inCaseProperty(r, tables.caseIgnorable) {
			continue
		}
		return inCaseProperty(r, tables.cased)
	}
	return false
}

// StartsWithCasedLetter reports whether s starts with a cased letter after ignoring leading
// case-ignorable characters. poller is as for [ToLowerCase].
func StartsWithCasedLetter(poller poll.Poller, s string) bool {
	return StartsWithCasedLetterVersion(poller, unicodeversion.Default(), s)
}

// StartsWithCasedLetterVersion reports whether s starts with a cased letter after ignoring leading
// case-ignorable characters for the given Unicode version.
func StartsWithCasedLetterVersion(poller poll.Poller, ver unicodeversion.Version, s string) bool {
	return startsWithCasedLetter(poller, caseTablesFor(ver), s)
}

func startsWithCasedLetter(poller poll.Poller, tables *caseVersionTables, s string) bool {
	var n int
	for _, r := range s {
		if n++; n%pollRunes == 0 && poller != nil {
			poller.Poll()
		}
		if inCaseProperty(r, tables.caseIgnorable) {
			continue
		}
		return inCaseProperty(r, tables.cased)
	}
	return false
}

// inCaseProperty reports whether r is in a half-open range delimited by bounds.
func inCaseProperty(r rune, bounds []rune) bool {
	i := sort.Search(len(bounds), func(i int) bool { return bounds[i] > r })
	return i%2 != 0
}

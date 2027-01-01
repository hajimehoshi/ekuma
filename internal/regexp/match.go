// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package regexp

import (
	"cmp"
	"errors"
	"math"
	"math/bits"
	"slices"
	"strings"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/unicodeversion"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
	"github.com/hajimehoshi/ekuma/internal/xstrings"
)

// ErrStackOverflow is returned when a [Matcher]'s backtracking stack exceeds its limit.
var ErrStackOverflow = errors.New("regexp: backtrack stack overflow")

// defaultMaxStack is the maximum number of backtracking stack frames.
const defaultMaxStack = 2 << 20

const (
	// maxIdleStack is the largest backtracking stack capacity retained between matches.
	maxIdleStack = 4096

	// maxIdleCaptures is the largest capture/output/scratch slice capacity retained between matches.
	maxIdleCaptures = 256

	// maxIdleRegs is the largest repetition register slice capacity retained between matches.
	maxIdleRegs = 256

	// maxIdleLooks is the largest lookaround stack capacity retained between matches.
	maxIdleLooks = 64
)

// Positions.
//
// The matcher works on the bytes of the WTF-8 subject. A position is a byte offset, except
// that the low surrogate of a four-byte sequence, which is a code unit of its own, is at the
// offset of the sequence plus two. Such a position is called a middle position. Only matching
// without the u and v flags reaches them.

type frameKind uint8

const (
	fChoice   frameKind = iota // resume at pc with pos
	fCap                       // restore caps[n] to pos
	fReg                       // restore regs[n] to pos
	fLook                      // the start of a lookaround: the iLookStart at pc, at pos
	fStar                      // a greedy iStar at pc that can give back characters down to n
	fLazyStar                  // a lazy iStar at pc that can take more characters, n so far
	fRepSkip                   // a fast-forwarded zero-width mandatory repeat at pc (iRepCheck), pos, next count n
)

type frame struct {
	kind frameKind
	pc   int32
	pos  int
	n    int
}

// Matcher holds the state of matching. It can be reused for any number of matches of any
// regular expressions, but not by several goroutines at once.
type Matcher struct {
	caps  []int
	regs  []int
	stack []frame
	looks []int
	out   []int

	// MaxStack is the backtracking stack frame limit. A non-positive value uses the default.
	MaxStack  int
	maxStack  int
	overflow  bool
	oversized bool

	// dirty is the number of the first captures in the capacity of caps that may hold anything but
	// -1. The others hold -1, but for the start of the match.
	dirty int

	s      wtf8.String
	ascii  bool
	asciiS wtf8.String // the subject ascii was computed for
	poller poll.Poller
	steps  int

	// last is a known position of s, which speeds up the conversions of indices.
	lastS wtf8.String
	last  wtf8.Pos

	// order is scratch space for sorting capture endpoints on non-ASCII subjects with multiple captures.
	order []int

	// capsLow records which capture endpoints in caps sit on the low surrogate of a 4-byte
	// sequence, so [Matcher.Span] needs no reference to the subject string after match returns.
	capsLow []bool

	// lastSubject fingerprint used by [Matcher.HasLastSubject] without pinning the subject string.
	lastLen   int
	lastFirst byte
	lastLast  byte

	// parkPos is the greedy extent reached by prog.parkPC during the current run attempt,
	// or -1 when not reached.
	parkPos int
}

const pollInterval = 1 << 14

// scanChunk is the number of bytes that a loop over the characters of the subject reads between
// two checks for an interruption.
const scanChunk = 1 << 18

// quickScan is the number of bytes up to which a loop over the characters of the subject counts
// as one step.
const quickScan = 1 << 6

// SetASCII records whether s, the subject of the matches that follow, consists of ASCII
// characters only.
func (m *Matcher) SetASCII(s wtf8.String, ascii bool) {
	m.asciiS, m.ascii = s, ascii
}

// SetPosition records a known code-unit position in s to speed up index conversions.
func (m *Matcher) SetPosition(s wtf8.String, p wtf8.Pos) {
	m.lastS, m.last = s, p
}

// Match matches re against s at the code unit index start, or after it unless re is sticky.
// It returns the start and end code unit indices of the whole match and of each capturing
// group, -1 for the groups that did not participate, or nil when there is no match.
// It returns [ErrStackOverflow] when the backtracking stack exceeds its limit.
// The result is valid until the next use of m. poller may be nil.
func (re *Regexp) Match(poller poll.Poller, m *Matcher, s wtf8.String, start int) ([]int, error) {
	return re.match(poller, m, s, start, len(s), re.flags&FlagSticky != 0)
}

// Find is like [Regexp.Match], but it finds the first match at start or after it even when re is
// sticky.
func (re *Regexp) Find(poller poll.Poller, m *Matcher, s wtf8.String, start int) ([]int, error) {
	return re.match(poller, m, s, start, len(s), false)
}

// FindBeforeEnd is like [Regexp.Find], but when s is non-empty it only attempts matches starting
// strictly before the end of s.
func (re *Regexp) FindBeforeEnd(poller poll.Poller, m *Matcher, s wtf8.String, start int) ([]int, error) {
	maxStart := len(s)
	if maxStart > 0 {
		maxStart--
	}
	return re.match(poller, m, s, start, maxStart, false)
}

// ReleaseIdle clears retained subject and poller references and drops oversized capture and output
// buffers retained from a previous match.
func (m *Matcher) ReleaseIdle() {
	m.s = ""
	m.asciiS = ""
	m.lastS = ""
	m.poller = nil
	m.releaseIdleBuffers()
}

func (m *Matcher) releaseIdleBuffers() {
	if cap(m.caps) > maxIdleCaptures {
		m.caps = nil
		m.dirty = 0
	}
	if cap(m.out) > maxIdleCaptures {
		m.out = nil
	}
	if cap(m.capsLow) > maxIdleCaptures {
		m.capsLow = nil
	}
}

func (m *Matcher) release(matched bool) {
	m.s = ""
	m.asciiS = ""
	if m.lastS != "" {
		m.lastS = ""
	}
	m.poller = nil
	if m.oversized {
		m.releaseOversized(matched)
	}
}

//go:noinline
func (m *Matcher) releaseOversized(matched bool) {
	if cap(m.stack) > maxIdleStack {
		m.stack = nil
	}
	if cap(m.regs) > maxIdleRegs {
		m.regs = nil
	}
	if cap(m.looks) > maxIdleLooks {
		m.looks = nil
	}
	if cap(m.order) > maxIdleCaptures {
		m.order = nil
	}
	if !matched {
		m.releaseIdleBuffers()
		m.oversized = false
	} else {
		m.oversized = cap(m.caps) > maxIdleCaptures || cap(m.out) > maxIdleCaptures || cap(m.capsLow) > maxIdleCaptures
	}
}

//go:noinline
func (m *Matcher) growCaps(n int) {
	completed := false
	defer func() {
		if !completed {
			m.release(false)
		}
	}()
	m.caps = poll.MakeSlice[int](m.poller, n)
	m.dirty = n
	if cap(m.caps) > maxIdleCaptures {
		m.oversized = true
	}
	completed = true
}

//go:noinline
func (m *Matcher) growRegs(n int) {
	completed := false
	defer func() {
		if !completed {
			m.release(false)
		}
	}()
	m.regs = poll.MakeSlice[int](m.poller, n)
	if cap(m.regs) > maxIdleRegs {
		m.oversized = true
	}
	completed = true
}

func (m *Matcher) recordLastSubject(s wtf8.String) {
	m.lastLen = len(s)
	if len(s) > 0 {
		m.lastFirst = s[0]
		m.lastLast = s[len(s)-1]
	} else {
		m.lastFirst = 0
		m.lastLast = 0
	}
}

// sameStringIdentity reports whether a and b reference the same underlying string bytes
// without scanning string contents.
func sameStringIdentity(a, b wtf8.String) bool {
	return len(a) == len(b) && (len(a) == 0 || unsafe.StringData(string(a)) == unsafe.StringData(string(b)))
}

func (re *Regexp) match(poller poll.Poller, m *Matcher, s wtf8.String, start, maxStart int, sticky bool) ([]int, error) {
	prog := re.prog
	m.s = s
	m.overflow = false
	// The step budget carries over from the previous match, so that a loop of cheap
	// matches still polls.
	m.poller = poller
	if len(s) == 0 {
		m.asciiS, m.ascii = s, true
	} else if !sameStringIdentity(s, m.asciiS) {
		m.asciiS, m.ascii = s, m.isASCII(s)
	}
	if m.ascii && prog.noASCII {
		if m.steps--; m.steps <= 0 {
			m.poll()
		}
		m.release(false)
		return nil, nil
	}
	if m.oversized && prog.ncaps <= maxIdleCaptures {
		m.releaseIdleBuffers()
	}
	if cap(m.caps) < prog.ncaps {
		m.growCaps(prog.ncaps)
	}
	m.caps = m.caps[:prog.ncaps]
	if cap(m.regs) < 2*prog.nregs {
		m.growRegs(2 * prog.nregs)
	}
	m.regs = m.regs[:2*prog.nregs]

	m.maxStack = m.MaxStack
	if m.maxStack <= 0 {
		m.maxStack = defaultMaxStack
	}
	if cap(m.stack) > m.maxStack {
		m.stack = m.stack[:0:m.maxStack]
	}
	pos := m.bytePos(start)
	if pos < 0 || pos > maxStart {
		m.release(false)
		return nil, nil
	}
	if prog.unicode && m.isMiddle(pos) {
		pos -= 2
	}
	if prog.anchored {
		// Every match starts at the start of the subject, with the prefix.
		if pos != 0 || !m.hasPrefix(s, prog.prefix) {
			m.chargeMiss(1)
			m.release(false)
			return nil, nil
		}
		sticky = true
	}
	// need is the position of the first prog.need at or after an earlier pos+prog.needMin.
	need := -1
	for {
		// The search for the required literal goes first, since it can skip much of the subject
		// faster than the scan for the first characters.
		if prog.need != "" && need < pos+prog.needMin {
			// A character spans at least one byte.
			from := pos + prog.needMin
			if from > len(s) {
				m.chargeMiss(1)
				m.release(false)
				return nil, nil
			}
			i := m.index(s[from:], prog.need, prog.needKey)
			if i < 0 {
				m.release(false)
				return nil, nil
			}
			need = from + i
			// In an ASCII subject, a character spans exactly one byte.
			if !sticky && m.ascii && prog.needMax != unbounded && need-prog.needMax > pos {
				pos = need - prog.needMax
				if pos > maxStart {
					m.release(false)
					return nil, nil
				}
			}
		}
		if !sticky {
			p := m.skip(prog, pos)
			if p < 0 || p > maxStart {
				m.release(false)
				return nil, nil
			}
			if p != pos {
				pos = p
				if prog.need != "" && need < pos+prog.needMin {
					// The literal found is too early for a match from pos.
					continue
				}
			}
			if prog.whole {
				// skip found a match. It counted the bytes before it as steps, and the match counts
				// as one, so that a loop of matches polls.
				if m.steps--; m.steps <= 0 {
					m.poll()
				}
				m.dirty = max(m.dirty, 2)
				m.caps[0], m.caps[1] = pos, pos+len(prog.prefix)
				res := m.results()
				m.release(true)
				return res, nil
			}
			if (m.ascii || prog.foldNonASCII) && prog.foldWhole {
				if m.steps--; m.steps <= 0 {
					m.poll()
				}
				m.dirty = max(m.dirty, 2)
				m.caps[0], m.caps[1] = pos, pos+len(prog.foldPrefix)
				res := m.results()
				m.release(true)
				return res, nil
			}
		}
		m.parkPos = -1
		if m.ascii && prog.asciiStepCost <= pollInterval {
			if m.runASCII(prog, pos) {
				res := m.results()
				m.release(true)
				return res, nil
			}
		} else if m.run(prog, pos) {
			res := m.results()
			m.release(true)
			return res, nil
		}
		if m.overflow {
			m.release(false)
			return nil, ErrStackOverflow
		}
		if sticky || pos >= maxStart {
			m.release(false)
			return nil, nil
		}
		if m.parkPos > pos {
			pos = m.parkPos
			if pos > maxStart {
				m.release(false)
				return nil, nil
			}
			continue
		}
		if m.ascii {
			pos++
		} else {
			pos = m.advance(pos, prog.unicode)
			if pos > maxStart {
				m.release(false)
				return nil, nil
			}
		}
	}
}

// skip returns the first position from pos where a match can start, or -1.
func (m *Matcher) skip(prog *program, pos int) int {
	s := m.s
	if (m.ascii || prog.foldNonASCII) && prog.foldPrefix != "" {
		i := m.indexFoldASCII(s[pos:], prog.foldPrefix, prog.foldPrefixKey)
		if i < 0 {
			return -1
		}
		return pos + i
	}
	if prog.prefix != "" {
		i := m.index(s[pos:], prog.prefix, prog.prefixKey)
		if i < 0 {
			return -1
		}
		return pos + i
	}
	t := prog.first
	if t == nil {
		return pos
	}
	if m.ascii && prog.firstASCIICount == 0 {
		m.chargeMiss(1)
		return -1
	}
	if len(s)-pos > scanChunk {
		return m.skipLong(prog, pos)
	}
	start := pos
	if m.ascii {
		switch prog.firstASCIICount {
		case 1:
			//ekuma:bounded-chunk scans chunks bounded by pollChunk inside polled matcher loop
			j := strings.IndexByte(string(s[pos:]), prog.firstB0)
			if j < 0 {
				pos = len(s)
			} else {
				pos += j
			}
		case 2, 3, 4:
			j := indexBytes(string(s[pos:]), prog.firstASCIICount, prog.firstB0, prog.firstB1, prog.firstB2, prog.firstB3)
			if j < 0 {
				pos = len(s)
			} else {
				pos += j
			}
		case firstASCIIRange:
			j := indexRangeASCII(string(s[pos:]), prog.firstB0, prog.firstB1)
			if j < 0 {
				pos = len(s)
			} else {
				pos += j
			}
		default:
			//ekuma:bounded-chunk guarded by len(s)-pos <= scanChunk (longer inputs delegate to polled skipLong)
			for pos < len(s) && !t[s[pos]] {
				pos++
			}
		}
	} else {
		//ekuma:bounded-chunk guarded by len(s)-pos <= scanChunk (longer inputs delegate to polled skipLong)
		for pos < len(s) && !t[s[pos]] {
			pos = m.advance(pos, prog.unicode)
		}
	}
	if pos >= len(s) {
		m.chargeMiss(len(s) - start)
		return -1
	}
	m.chargeScan(pos - start)
	return pos
}

// firstSearchWindow is the size of the first window that indexBytes searches.
const firstSearchWindow = 1 << 8

// indexBytes returns the index in s of the first of the first n bytes of b0 to b3, or -1.
// n is from 2 to 4.
func indexBytes(s string, n uint8, b0, b1, b2, b3 byte) int {
	// A byte that is far away or absent must not cost a scan of all of s, since the next search
	// starts just after the result. Growing windows keep the work linear in the result.
	start := 0
	for window := firstSearchWindow; len(s)-start > window; window *= 2 {
		if i := indexBytesIn(s[start:start+window], n, b0, b1, b2, b3); i >= 0 {
			return start + i
		}
		start += window
	}
	i := indexBytesIn(s[start:], n, b0, b1, b2, b3)
	if i < 0 {
		return -1
	}
	return start + i
}

// indexBytesIn is indexBytes for one window, which it can scan once for each byte.
func indexBytesIn(window string, n uint8, b0, b1, b2, b3 byte) int {
	switch n {
	case 2:
		return indexByte2(window, b0, b1)
	case 3:
		return indexByte3(window, b0, b1, b2)
	default:
		return indexByte4(window, b0, b1, b2, b3)
	}
}

func indexByte2(s string, b0, b1 byte) int {
	//ekuma:bounded-chunk scans chunks bounded by pollChunk inside polled matcher loop
	i0 := strings.IndexByte(s, b0)
	if i0 < 0 {
		//ekuma:bounded-chunk scans chunks bounded by pollChunk inside polled matcher loop
		return strings.IndexByte(s, b1)
	}
	if i0 == 0 {
		return 0
	}
	//ekuma:bounded-chunk scans chunks bounded by pollChunk inside polled matcher loop
	if i1 := strings.IndexByte(s[:i0], b1); i1 >= 0 {
		return i1
	}
	return i0
}

func indexByte3(s string, b0, b1, b2 byte) int {
	best := indexByte2(s, b0, b1)
	if best < 0 {
		//ekuma:bounded-chunk scans chunks bounded by pollChunk inside polled matcher loop
		return strings.IndexByte(s, b2)
	}
	if best == 0 {
		return 0
	}
	//ekuma:bounded-chunk scans chunks bounded by pollChunk inside polled matcher loop
	if i2 := strings.IndexByte(s[:best], b2); i2 >= 0 {
		return i2
	}
	return best
}

func indexByte4(s string, b0, b1, b2, b3 byte) int {
	best := indexByte3(s, b0, b1, b2)
	if best < 0 {
		//ekuma:bounded-chunk scans chunks bounded by pollChunk inside polled matcher loop
		return strings.IndexByte(s, b3)
	}
	if best == 0 {
		return 0
	}
	//ekuma:bounded-chunk scans chunks bounded by pollChunk inside polled matcher loop
	if i3 := strings.IndexByte(s[:best], b3); i3 >= 0 {
		return i3
	}
	return best
}

func indexRangeASCII(s string, lo, hi byte) int {
	const (
		ones = 0x0101010101010101
		high = 0x8080808080808080
	)
	addLo := uint64(128-lo) * ones
	addHi := uint64(127-hi) * ones
	pos := 0
	//ekuma:bounded-chunk only called on chunks bounded by scanChunk inside polled matcher loop
	for pos+8 <= len(s) {
		sub := s[pos : pos+8]
		w := uint64(sub[0]) | uint64(sub[1])<<8 | uint64(sub[2])<<16 | uint64(sub[3])<<24 |
			uint64(sub[4])<<32 | uint64(sub[5])<<40 | uint64(sub[6])<<48 | uint64(sub[7])<<56
		if r := (w + addLo) &^ (w + addHi) & high; r != 0 {
			return pos + bits.TrailingZeros64(r)>>3
		}
		pos += 8
	}
	//ekuma:bounded-chunk only called on chunks bounded by scanChunk inside polled matcher loop
	for pos < len(s) {
		if b := s[pos]; b >= lo && b <= hi {
			return pos
		}
		pos++
	}
	return -1
}

func (m *Matcher) equalFoldASCII(s, lower wtf8.String) bool {
	for i := range len(lower) {
		if i > 0 && i&(scanChunk-1) == 0 && m.poller != nil {
			m.pollChecked()
		}
		c := lower[i]
		b := s[i]
		if b == c {
			continue
		}
		if c >= 'a' && c <= 'z' && b == c-32 {
			continue
		}
		return false
	}
	return true
}

func (m *Matcher) indexFoldASCII(s, lower wtf8.String, key int) int {
	n := len(lower)
	if n > len(s) {
		m.chargeMiss(1)
		return -1
	}
	if n > maxSearchLiteral {
		return m.twoWayIndexFoldASCII(s, lower)
	}
	c := lower[key]
	isLetter := c >= 'a' && c <= 'z'
	steps := 0
	fails := 0
	for i := key; i < len(s); i++ {
		if steps >= scanChunk {
			m.poll()
			steps = 0
		}
		end := i + min(scanChunk, len(s)-i)
		var j int
		if isLetter {
			j = indexBytes(string(s[i:end]), 2, c, c-32, 0, 0)
		} else {
			j = strings.IndexByte(string(s[i:end]), c)
		}
		if j < 0 {
			steps += end - i
			if end >= len(s) {
				m.chargeMiss(steps)
				return -1
			}
			i = end - 1
			continue
		}
		i += j
		start := i - key
		if start+n > len(s) {
			m.chargeMiss(steps + j + (len(s) - i))
			return -1
		}
		if m.equalFoldASCII(s[start:start+n], lower) {
			m.chargeScan(steps + j + n)
			return start
		}
		// Each failed candidate counts as a comparison of all of lower, and once those exceed a
		// linear budget, two-way search takes over.
		if fails++; fails > 16 && fails > 16+4*(start/n) {
			m.chargeScan(steps + j + n)
			if k := m.twoWayIndexFoldASCII(s[start+1:], lower); k >= 0 {
				return start + 1 + k
			}
			return -1
		}
		steps += j + n
	}
	m.chargeMiss(steps)
	return -1
}

//go:noinline
func (m *Matcher) twoWayIndexFoldASCII(s, lower wtf8.String) int {
	completed := false
	defer func() {
		if !completed {
			m.release(false)
		}
	}()
	i := xstrings.TwoWayIndex(m.poller, len(s), len(lower), s, lower, func(s *wtf8.String, i int) uint16 {
		c := (*s)[i]
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		return uint16(c)
	})
	completed = true
	if len(s) < poll.Interval {
		if i < 0 {
			m.chargeMiss(len(s))
		} else {
			m.chargeScan(i + len(lower))
		}
	}
	return i
}

// skipLong is skip for the first characters of prog in a long rest of the subject.
func (m *Matcher) skipLong(prog *program, pos int) int {
	s := m.s
	t := prog.first
	for {
		start := pos
		stop := pos + min(scanChunk, len(s)-pos)
		if m.ascii {
			switch prog.firstASCIICount {
			case 1:
				if j := strings.IndexByte(string(s[pos:stop]), prog.firstB0); j >= 0 {
					pos += j
				} else {
					pos = stop
				}
			case 2, 3, 4:
				if j := indexBytes(string(s[pos:stop]), prog.firstASCIICount, prog.firstB0, prog.firstB1, prog.firstB2, prog.firstB3); j >= 0 {
					pos += j
				} else {
					pos = stop
				}
			case firstASCIIRange:
				if j := indexRangeASCII(string(s[pos:stop]), prog.firstB0, prog.firstB1); j >= 0 {
					pos += j
				} else {
					pos = stop
				}
			default:
				//ekuma:bounded-chunk inner loops are chunked to stop <= pos+scanChunk and outer loop calls m.poll()
				for pos < stop && !t[s[pos]] {
					pos++
				}
			}
		} else {
			//ekuma:bounded-chunk inner loops are chunked to stop <= pos+scanChunk and outer loop calls m.poll()
			for pos < stop && !t[s[pos]] {
				pos = m.advance(pos, prog.unicode)
			}
		}
		if pos >= len(s) {
			m.chargeMiss(pos - start)
			return -1
		}
		if pos < stop || t[s[pos]] {
			m.chargeScan(pos - start)
			return pos
		}
		m.poll()
	}
}

// index returns the index of the first lit in s, or -1, in time linear in the lengths of s and lit.
// key is the offset in lit of the byte that the search looks for first.
func (m *Matcher) index(s, lit wtf8.String, key int) int {
	n := len(lit)
	if n > len(s) {
		m.chargeMiss(1)
		return -1
	}
	if key == 0 && n <= xstrings.ShortSub && len(s) <= scanChunk {
		i := strings.Index(string(s), string(lit))
		if i < 0 {
			m.chargeMiss(len(s))
			return -1
		}
		m.chargeScan(i + n)
		return i
	}
	if key == 0 || n > xstrings.ShortSub || len(s) > scanChunk {
		i := m.indexSlow(s, lit)
		if len(s) < poll.Interval {
			if i < 0 {
				m.chargeMiss(len(s))
			} else {
				m.chargeScan(i + n)
			}
		}
		return i
	}
	c := lit[key]
	fails := 0
	for i := key; ; i++ {
		j := strings.IndexByte(string(s[i:]), c)
		if j < 0 {
			m.chargeMiss(len(s))
			return -1
		}
		i += j
		start := i - key
		if start+n > len(s) {
			m.chargeMiss(len(s))
			return -1
		}
		if s[start:start+n] == lit {
			m.chargeScan(start + n)
			return start
		}
		// Each failed candidate counts as a comparison of all of lit, and once those exceed a
		// linear budget, xstrings.Index takes over.
		if fails++; fails > 16+4*(start/n) {
			m.chargeScan(start + 1)
			rest := s[start+1:]
			if k := m.indexSlow(rest, lit); k >= 0 {
				if len(rest) < poll.Interval {
					m.chargeScan(k + n)
				}
				return start + 1 + k
			}
			if len(rest) < poll.Interval {
				m.chargeMiss(len(rest))
			}
			return -1
		}
	}
}

//go:noinline
func (m *Matcher) indexSlow(s, lit wtf8.String) int {
	completed := false
	defer func() {
		if !completed {
			m.release(false)
		}
	}()
	i := xstrings.Index(m.poller, s, lit)
	completed = true
	return i
}

// advance returns the position of the next code unit, or of the next code point in unicode mode.
func (m *Matcher) advance(pos int, unicodeMode bool) int {
	s := m.s
	b := s[pos]
	switch {
	case b < 0x80:
		return pos + 1
	case b < 0xC0:
		return pos + 2
	case b < 0xE0:
		return pos + 2
	case b < 0xF0:
		return pos + 3
	}
	if unicodeMode {
		return pos + 4
	}
	return pos + 2
}

func (m *Matcher) isMiddle(pos int) bool {
	return pos < len(m.s) && m.s[pos]&0xC0 == 0x80
}

func (m *Matcher) isASCII(s wtf8.String) bool {
	if len(s) <= scanChunk {
		m.chargeScan(len(s))
		return wtf8.IsASCII(s)
	}
	for off := 0; off < len(s); {
		if off > 0 {
			m.poll()
		}
		end := off + min(scanChunk, len(s)-off)
		if !wtf8.IsASCII(s[off:end]) {
			m.chargeScan(end - off)
			return false
		}
		off = end
	}
	return true
}

// bytePos converts the code unit index u to a position, or returns -1 when u is out of range.
func (m *Matcher) bytePos(u int) int {
	if u < 0 {
		return -1
	}
	if m.ascii {
		if u > len(m.s) {
			return -1
		}
		return u
	}
	from := wtf8.Pos{}
	if sameStringIdentity(m.lastS, m.s) {
		from = m.last
	}
	p := m.seekPos(m.s, from, u)
	m.lastS, m.last = m.s, p
	if p.Unit < u {
		return -1
	}
	if p.Low {
		return p.Byte + 2
	}
	return p.Byte
}

func (m *Matcher) seekPos(s wtf8.String, from wtf8.Pos, unit int) wtf8.Pos {
	if unit <= 0 {
		return wtf8.Pos{}
	}
	p := from
	if unit < p.Unit/2 {
		p = wtf8.Pos{}
	}
	dist := unit - p.Unit
	if dist < 0 {
		dist = -dist
	}
	if dist <= scanChunk {
		m.chargeScan(dist)
		return wtf8.Seek(s, p, unit)
	}
	for p.Unit < unit && p.Byte < len(s) {
		next := p.Unit + min(scanChunk, unit-p.Unit)
		p = wtf8.Seek(s, p, next)
		if p.Unit < unit && p.Byte < len(s) {
			m.poll()
		}
	}
	for p.Unit > unit {
		next := p.Unit - min(scanChunk, p.Unit-unit)
		p = wtf8.Seek(s, p, next)
		if p.Unit > unit {
			m.poll()
		}
	}
	return p
}

// unitIndex converts the position pos to a code unit index.
func (m *Matcher) unitIndex(pos int) int {
	if m.ascii {
		return pos
	}
	s := m.s
	p := wtf8.Pos{}
	if sameStringIdentity(m.lastS, s) {
		p = m.last
		if p.Low {
			p.Low = false
			p.Unit--
		}
	}
	// A middle position is one code unit after the start of its sequence.
	q, middle := pos, m.isMiddle(pos)
	if middle {
		q -= 2
	}
	var u int
	switch {
	case q >= p.Byte:
		u = p.Unit + m.countUnits(s[p.Byte:q])
	case q < p.Byte/2:
		u = m.countUnits(s[:q])
	default:
		u = p.Unit - m.countUnits(s[q:p.Byte])
	}
	m.lastS, m.last = s, wtf8.Pos{Unit: u, Byte: q}
	if middle {
		return u + 1
	}
	return u
}

// countUnits returns the number of UTF-16 code units of s, polling periodically on long slices.
func (m *Matcher) countUnits(s wtf8.String) int {
	if len(s) <= scanChunk {
		if len(s) > quickScan {
			m.steps -= len(s)
			if m.steps <= 0 {
				m.poll()
			}
		}
		return countUnits(s)
	}
	u := 0
	for len(s) > 0 {
		n := wtf8.ChunkEnd(s, scanChunk)
		u += countUnits(s[:n])
		s = s[n:]
		m.poll()
	}
	return u
}

// countUnits returns the number of code units of s, which holds whole characters.
func countUnits(s wtf8.String) int {
	const high = 0x8080808080808080
	// Each byte is one code unit, except that a continuation byte is none and the first byte
	// of a four-byte sequence is two.
	n := len(s)
	//ekuma:bounded-chunk only called from countUnitsPolled on slices of length <= scanChunk
	for len(s) >= 8 {
		x := uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
			uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56
		s = s[8:]
		if x&high == 0 {
			continue
		}
		n -= bits.OnesCount64(x & ^(x << 1) & high)
		n += bits.OnesCount64(x & (x << 1) & (x << 2) & (x << 3) & high)
	}
	//ekuma:bounded-chunk only called from countUnitsPolled on slices of length <= scanChunk
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c&0xC0 == 0x80:
			n--
		case c >= 0xF0:
			n++
		}
	}
	return n
}

func (m *Matcher) results() []int {
	m.recordLastSubject(m.s)
	n := len(m.caps)
	if !m.ascii || cap(m.out) < n || n > pollInterval {
		return m.resultsSlow()
	}
	out := m.out[:n]
	m.out = out
	for i := 0; i < n; i += 2 {
		a, b := m.caps[i], m.caps[i+1]
		if a < 0 || b < 0 {
			a, b = -1, -1
		}
		out[i], out[i+1] = a, b
	}
	return out
}

//go:noinline
func (m *Matcher) resultsSlow() []int {
	completed := false
	defer func() {
		if !completed {
			m.release(false)
		}
	}()
	n := len(m.caps)
	if cap(m.out) < n {
		m.out = poll.MakeSlice[int](m.poller, n)
		if cap(m.out) > maxIdleCaptures {
			m.oversized = true
		}
	}
	m.out = m.out[:n]
	if m.ascii {
		for i := 0; i < n; i += 2 {
			if m.steps--; m.steps <= 0 {
				m.poll()
			}
			a, b := m.caps[i], m.caps[i+1]
			if a < 0 || b < 0 {
				a, b = -1, -1
			}
			m.out[i], m.out[i+1] = a, b
		}
		completed = true
		return m.out
	}
	if cap(m.capsLow) < n {
		m.capsLow = poll.MakeSlice[bool](m.poller, n)
		if cap(m.capsLow) > maxIdleCaptures {
			m.oversized = true
		}
	}
	m.capsLow = m.capsLow[:n]
	if n == 2 {
		if m.caps[0] < 0 || m.caps[1] < 0 {
			m.out[0], m.out[1] = -1, -1
			m.capsLow[0], m.capsLow[1] = false, false
			completed = true
			return m.out
		}
		m.capsLow[0] = m.isMiddle(m.caps[0])
		m.capsLow[1] = m.isMiddle(m.caps[1])
		m.out[0] = m.unitIndex(m.caps[0])
		m.out[1] = m.unitIndex(m.caps[1])
		completed = true
		return m.out
	}
	out := m.resultsNonASCIIMany()
	completed = true
	return out
}

//go:noinline
func (m *Matcher) resultsNonASCIIMany() []int {
	n := len(m.caps)
	// Sort participating capture endpoints by byte offset and sweep once so converting many
	// nested or out-of-order captures scans the subject at most once.
	m.order = m.order[:0]
	for i := 0; i < n; i += 2 {
		if m.steps--; m.steps <= 0 {
			m.poll()
		}
		if m.caps[i] < 0 || m.caps[i+1] < 0 {
			m.out[i], m.out[i+1] = -1, -1
			m.capsLow[i], m.capsLow[i+1] = false, false
			continue
		}
		m.order = poll.AppendSlice(m.poller, m.order, i, i+1)
	}
	if cap(m.order) > maxIdleCaptures {
		m.oversized = true
	}
	if len(m.order) == 0 {
		return m.out
	}
	poll.SortFunc(m.poller, m.order, pollInterval, func(a, b int) int {
		return cmp.Compare(m.caps[a], m.caps[b])
	})
	idx0 := m.order[0]
	p0 := m.caps[idx0]
	m.capsLow[idx0] = m.isMiddle(p0)
	u0 := m.unitIndex(p0)
	m.out[idx0] = u0
	prevP, prevOut, prevLow := p0, u0, m.capsLow[idx0]
	curByte, curUnit := m.last.Byte, m.last.Unit
	s := m.s
	for k := 1; k < len(m.order); k++ {
		if m.steps--; m.steps <= 0 {
			m.poll()
		}
		idx := m.order[k]
		p := m.caps[idx]
		if p == prevP {
			m.out[idx] = prevOut
			m.capsLow[idx] = prevLow
			continue
		}
		q, middle := p, m.isMiddle(p)
		if middle {
			q -= 2
		}
		if q > curByte {
			curUnit += m.countUnits(s[curByte:q])
			curByte = q
		}
		out := curUnit
		if middle {
			out++
		}
		m.out[idx] = out
		m.capsLow[idx] = middle
		prevP, prevOut, prevLow = p, out, middle
	}
	m.lastS, m.last = s, wtf8.Pos{Unit: curUnit, Byte: curByte}
	return m.out
}

// HasLastSubject reports whether s matches the subject of the last match held by m.
func (m *Matcher) HasLastSubject(s wtf8.String) bool {
	if len(s) != m.lastLen {
		return false
	}
	return len(s) == 0 || s[0] == m.lastFirst && s[len(s)-1] == m.lastLast
}

// Span returns the positions in the subject of the start and the end of the capture i of the last
// match, which must have matched. They are valid until the next match.
func (m *Matcher) Span(i int) (start, end wtf8.Pos) {
	return m.position(2 * i), m.position(2*i + 1)
}

// position returns the position of the element k of the captures of the last match. A position in
// the middle of a four-byte sequence is its low surrogate.
func (m *Matcher) position(k int) wtf8.Pos {
	pos, unit := m.caps[k], m.out[k]
	if !m.ascii && k < len(m.capsLow) && m.capsLow[k] {
		return wtf8.Pos{Unit: unit, Byte: pos - 2, Low: true}
	}
	return wtf8.Pos{Unit: unit, Byte: pos}
}

// next reads the character at pos. It returns the character and the position after it,
// or -1 at the end of the input.
func (m *Matcher) next(pos int, unicodeMode bool) (rune, int) {
	s := m.s
	if pos >= len(s) {
		return 0, -1
	}
	b := s[pos]
	switch {
	case b < 0x80:
		return rune(b), pos + 1
	case b < 0xC0:
		r := decode4(s[pos-2:])
		return 0xDC00 + (r-0x10000)&0x3FF, pos + 2
	case b < 0xE0:
		return rune(b&0x1F)<<6 | rune(s[pos+1]&0x3F), pos + 2
	case b < 0xF0:
		return rune(b&0x0F)<<12 | rune(s[pos+1]&0x3F)<<6 | rune(s[pos+2]&0x3F), pos + 3
	}
	r := decode4(s[pos:])
	if unicodeMode {
		return r, pos + 4
	}
	return 0xD800 + (r-0x10000)>>10, pos + 2
}

// prev reads the character before pos. It returns the character and its position,
// or -1 at the start of the input.
func (m *Matcher) prev(pos int, unicodeMode bool) (rune, int) {
	s := m.s
	if pos <= 0 {
		return 0, -1
	}
	if m.isMiddle(pos) {
		r := decode4(s[pos-2:])
		return 0xD800 + (r-0x10000)>>10, pos - 2
	}
	b := s[pos-1]
	if b < 0x80 {
		return rune(b), pos - 1
	}
	q := pos - 1
	for s[q]&0xC0 == 0x80 {
		q--
	}
	if s[q] >= 0xF0 {
		r := decode4(s[q:])
		if unicodeMode {
			return r, q
		}
		return 0xDC00 + (r-0x10000)&0x3FF, q + 2
	}
	r, _ := wtf8.DecodeRune(s[q:])
	return r, q
}

func decode4(s wtf8.String) rune {
	return rune(s[0]&0x07)<<18 | rune(s[1]&0x3F)<<12 | rune(s[2]&0x3F)<<6 | rune(s[3]&0x3F)
}

func isLineTerminator(r rune) bool {
	return r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029
}

//go:noinline
func atBufferEnd(s wtf8.String, pos int) bool {
	switch len(s) - pos {
	case 0:
		return true
	case 1:
		b := s[pos]
		return b == '\n' || b == '\r'
	case 2:
		return s[pos] == '\r' && s[pos+1] == '\n'
	case 3:
		return s[pos] == 0xE2 && s[pos+1] == 0x80 && (s[pos+2] == 0xA8 || s[pos+2] == 0xA9)
	default:
		return false
	}
}

//go:noinline
func atBufferEndASCII(s wtf8.String, pos int) bool {
	switch len(s) - pos {
	case 0:
		return true
	case 1:
		b := s[pos]
		return b == '\n' || b == '\r'
	case 2:
		return s[pos] == '\r' && s[pos+1] == '\n'
	default:
		return false
	}
}

func (m *Matcher) isWordAt(r rune, extended bool) bool {
	if r < 0x80 {
		return wordASCII[r>>6]&(1<<(r&63)) != 0
	}
	return extended && (r == 0x17F || r == 0x212A)
}

var wordASCII = newClass(wordSet).ascii

//go:noinline
func (m *Matcher) growStack(need int) bool {
	if need > m.maxStack {
		m.stack = nil
		m.overflow = true
		return false
	}
	completed := false
	defer func() {
		if !completed {
			m.release(false)
		}
	}()
	c := max(min(max(cap(m.stack)*2, 64), m.maxStack), need)
	ns := poll.MakeSliceCap[frame](m.poller, len(m.stack), c)
	//ekuma:bounded-bulk bounded by m.maxStack (defaultMaxStack = 2<<20 frames)
	copy(ns, m.stack)
	m.stack = ns
	if cap(m.stack) > maxIdleStack {
		m.oversized = true
	}
	completed = true
	return true
}

//go:noinline
func (m *Matcher) growStackOne() bool {
	return m.growStack(len(m.stack) + 1)
}

func (m *Matcher) pushLook(mark int) {
	if len(m.looks) == cap(m.looks) {
		m.growLooks()
	}
	m.looks = append(m.looks, mark)
}

//go:noinline
func (m *Matcher) growLooks() {
	completed := false
	defer func() {
		if !completed {
			m.release(false)
		}
	}()
	c := max(cap(m.looks)*2, 8)
	ns := poll.MakeSliceCap[int](m.poller, len(m.looks), c)
	poll.Copy(m.poller, ns, m.looks)
	m.looks = ns
	if cap(m.looks) > maxIdleLooks {
		m.oversized = true
	}
	completed = true
}

func (m *Matcher) push(f frame) bool {
	if len(m.stack) == cap(m.stack) {
		if !m.growStackOne() {
			return false
		}
	}
	m.stack = append(m.stack, f)
	return true
}

func (m *Matcher) setCap(i, pos int) bool {
	if len(m.stack) == cap(m.stack) {
		if !m.growStackOne() {
			return false
		}
	}
	m.stack = append(m.stack, frame{kind: fCap, n: i, pos: m.caps[i]})
	m.caps[i] = pos
	return true
}

func (m *Matcher) setReg(i, v int) bool {
	if len(m.stack) == cap(m.stack) {
		if !m.growStackOne() {
			return false
		}
	}
	m.stack = append(m.stack, frame{kind: fReg, n: i, pos: m.regs[i]})
	m.regs[i] = v
	return true
}

func (m *Matcher) poll() {
	m.steps = pollInterval
	if m.poller != nil {
		m.pollChecked()
	}
}

func (m *Matcher) chargeScan(n int) {
	if n <= quickScan {
		return
	}
	if m.steps -= n; m.steps <= 0 {
		m.poll()
	}
}

func (m *Matcher) chargeMiss(n int) {
	if m.steps -= max(1, n); m.steps <= 0 {
		m.poll()
	}
}

//go:noinline
func (m *Matcher) pollChecked() {
	completed := false
	defer func() {
		if !completed {
			m.release(false)
		}
	}()
	m.poller.Poll()
	completed = true
}

// run tries to match prog at pos.
func (m *Matcher) run(prog *program, pos int) bool {
	// A failed attempt restores every capture but the start of the match. A match, or one that
	// the poller stops, leaves them set. Captures 0 and 1 are always written on entry/match.
	if m.dirty > 2 {
		c := m.caps[2:m.dirty]
		for i := range c {
			if m.steps--; m.steps <= 0 {
				m.poll()
			}
			c[i] = -1
		}
	}
	if len(m.caps) > 2 {
		m.dirty = len(m.caps)
	} else {
		m.dirty = 0
	}
	m.stack = m.stack[:0]
	m.looks = m.looks[:0]
	m.maxStack = m.MaxStack
	if m.maxStack <= 0 {
		m.maxStack = defaultMaxStack
	}
	if cap(m.stack) > m.maxStack {
		m.stack = m.stack[:0:m.maxStack]
	}
	insts := prog.insts
	uni := prog.unicode
	s := m.s
	// insts[0] saves the start of the match, which no alternative needs to restore.
	m.caps[0] = pos
	pc := 1
	for {
		if m.steps--; m.steps <= 0 {
			m.poll()
		}
		in := &insts[pc]
		switch in.op {
		case iMatch:
			m.caps[1] = pos
			return true
		case iChar:
			var r rune
			var p int
			if in.back {
				r, p = m.prev(pos, uni)
			} else if pos < len(s) && s[pos] < 0x80 {
				r, p = rune(s[pos]), pos+1
			} else {
				r, p = m.next(pos, uni)
			}
			if p < 0 || r != rune(in.n) {
				goto fail
			}
			pos = p
			pc++
		case iSet:
			var r rune
			var p int
			if in.back {
				r, p = m.prev(pos, uni)
			} else if pos < len(s) && s[pos] < 0x80 {
				r, p = rune(s[pos]), pos+1
			} else {
				r, p = m.next(pos, uni)
			}
			if p < 0 || !in.cls.has(r) {
				goto fail
			}
			pos = p
			pc++
		case iFoldRun:
			end, ok := m.foldRun(prog.ver, prog.runs[in.n], pos, in.back, prog.unicode)
			if !ok {
				goto fail
			}
			pos = end
			pc++
		case iStr:
			lit := prog.strs[in.n]
			if !m.hasPrefix(s[pos:], lit) {
				goto fail
			}
			pos += len(lit)
			pc++
		case iJmp:
			pc = int(in.x)
		case iSplit:
			if !m.push(frame{kind: fChoice, pc: in.y, pos: pos}) {
				return false
			}
			pc = int(in.x)
		case iSave:
			if old := m.caps[in.n]; old != pos {
				if !m.push(frame{kind: fCap, n: int(in.n), pos: old}) {
					return false
				}
				m.caps[in.n] = pos
			}
			pc++
		case iLineStart:
			if pos != 0 {
				if in.n == 0 {
					goto fail
				}
				if r, _ := m.prev(pos, uni); !isLineTerminator(r) {
					goto fail
				}
			}
			pc++
		case iLineEnd:
			if pos != len(s) {
				if in.n == 0 {
					goto fail
				}
				if in.n == 2 {
					if !atBufferEnd(s, pos) {
						goto fail
					}
				} else if r, _ := m.next(pos, uni); !isLineTerminator(r) {
					goto fail
				}
			}
			pc++
		case iWordB:
			a, b := false, false
			if r, p := m.prev(pos, uni); p >= 0 {
				a = m.isWordAt(r, in.n == 1)
			}
			if r, p := m.next(pos, uni); p >= 0 {
				b = m.isWordAt(r, in.n == 1)
			}
			if (a != b) == in.neg {
				goto fail
			}
			pc++
		case iBackref:
			p, ok := m.backref(prog, in, pos, uni)
			if !ok {
				goto fail
			}
			pos = p
			pc++
		case iLookStart:
			m.pushLook(len(m.stack))
			if !m.push(frame{kind: fLook, pc: int32(pc), pos: pos}) {
				return false
			}
			pc++
		case iLookEnd:
			mark := m.looks[len(m.looks)-1]
			m.looks = m.looks[:len(m.looks)-1]
			start := &insts[in.x]
			pos = m.stack[mark].pos
			if start.neg {
				// The lookaround matched, so it fails: undo what it did.
				m.unwind(mark)
				goto fail
			}
			// Keep the effects but drop the alternatives inside the lookaround.
			out := mark
			for _, f := range m.stack[mark+1:] {
				if m.steps--; m.steps <= 0 {
					m.poll()
				}
				if f.kind == fCap || f.kind == fReg {
					m.stack[out] = f
					out++
				}
			}
			m.stack = m.stack[:out]
			pc = int(start.x)
		case iRepStart:
			if !m.setReg(int(in.n), 0) {
				return false
			}
			pc++
		case iRepCheck:
			c := m.regs[in.n]
			switch {
			case in.z != unbounded && c >= int(in.z):
				pc = int(in.x)
			case c < int(in.y):
				pc++
			case in.greedy:
				if !m.push(frame{kind: fChoice, pc: in.x, pos: pos}) {
					return false
				}
				pc++
			default:
				if !m.push(frame{kind: fChoice, pc: int32(pc + 1), pos: pos}) {
					return false
				}
				pc = int(in.x)
			}
		case iRepBody:
			if !m.markIteration(in, pos) {
				return false
			}
			pc++
		case iRepEnd:
			if !m.repEnd(in, pos) {
				goto fail
			}
			pc = int(in.x)
		case iStar:
			var pos2 int
			var ok bool
			if len(s)-pos > scanChunk {
				pos2, ok = m.starLong(in, pc, pos, uni)
			} else {
				pos2, ok = m.star(in, pc, s, pos, uni)
				if pos2-pos > quickScan {
					m.steps -= pos2 - pos
				}
			}
			if int32(pc) == prog.parkPC && pos == m.caps[0] && pos2 > pos {
				m.parkPos = pos2
			}
			if !ok {
				goto fail
			}
			pos = pos2
			pc++
		case iNoASCII:
			pc++
		case iAlt:
			if pos >= len(s) {
				goto fail
			}
			target := prog.altTables[in.n][s[pos]]
			if target < 0 {
				goto fail
			}
			pc = int(target)
		}
		continue

	fail:
		for {
			if len(m.stack) == 0 {
				if !m.overflow {
					m.dirty = 0
				}
				return false
			}
			if m.steps--; m.steps <= 0 {
				m.poll()
			}
			f := m.stack[len(m.stack)-1]
			m.stack = m.stack[:len(m.stack)-1]
			switch f.kind {
			case fChoice:
				pc, pos = int(f.pc), f.pos
			case fCap:
				m.caps[f.n] = f.pos
				continue
			case fReg:
				m.regs[f.n] = f.pos
				continue
			case fLook:
				m.looks = m.looks[:len(m.looks)-1]
				start := &insts[f.pc]
				if !start.neg {
					continue
				}
				// The negative lookaround did not match, so it succeeds.
				pc, pos = int(start.x), f.pos
			case fStar:
				// Give back one character.
				_, p := m.prev(f.pos, uni)
				if p > f.n {
					if !m.push(frame{kind: fStar, pc: f.pc, pos: p, n: f.n}) {
						continue
					}
				}
				pc, pos = int(f.pc)+1, p
			case fLazyStar:
				// Take one more character.
				in := &insts[f.pc]
				p, ok := m.oneChar(in, f.pos, uni)
				if !ok {
					continue
				}
				if in.y == unbounded || f.n+1 < int(in.y) {
					if !m.push(frame{kind: fLazyStar, pc: f.pc, pos: p, n: f.n + 1}) {
						continue
					}
				}
				pc, pos = int(f.pc)+1, p
			case fRepSkip:
				nextPC, nextPos, ok := m.repSkipBacktrack(f)
				if !ok {
					continue
				}
				pc, pos = nextPC, nextPos
			}
			break
		}
	}
}

func nextLiteralByte(prog *program, next *inst) (byte, bool) {
	if next.back || next.fold {
		return 0, false
	}
	if next.op == iChar && next.n < 0x80 {
		return byte(next.n), true
	}
	if next.op == iStr {
		if lit := prog.strs[next.n]; len(lit) > 0 && lit[0] < 0x80 {
			return lit[0], true
		}
	}
	return 0, false
}

// starASCIIScan advances pos up to limit while bytes match the iStar in on an ASCII subject.
func starASCIIScan(in *inst, s wtf8.String, pos, limit int) int {
	if in.cls != nil {
		cls := in.cls
		switch cls.negCount {
		case classNegAll:
			return limit
		case 1:
			//ekuma:bounded-chunk scans chunks bounded by pollChunk inside polled matcher loop
			if idx := strings.IndexByte(string(s[pos:limit]), cls.neg0); idx >= 0 {
				return pos + idx
			}
			return limit
		case 2:
			b0, b1 := cls.neg0, cls.neg1
			m0 := uint64(b0) * 0x0101010101010101
			m1 := uint64(b1) * 0x0101010101010101
			//ekuma:bounded-chunk only called when limit-pos <= scanChunk
			for pos+8 <= limit {
				sub := s[pos : pos+8]
				w := uint64(sub[0]) | uint64(sub[1])<<8 | uint64(sub[2])<<16 | uint64(sub[3])<<24 |
					uint64(sub[4])<<32 | uint64(sub[5])<<40 | uint64(sub[6])<<48 | uint64(sub[7])<<56
				x0 := w ^ m0
				z0 := (x0 - 0x0101010101010101) &^ x0 & 0x8080808080808080
				x1 := w ^ m1
				z1 := (x1 - 0x0101010101010101) &^ x1 & 0x8080808080808080
				if z := z0 | z1; z != 0 {
					return pos + bits.TrailingZeros64(z)>>3
				}
				pos += 8
			}
			//ekuma:bounded-chunk only called when limit-pos <= scanChunk
			for pos < limit && s[pos] != b0 && s[pos] != b1 {
				pos++
			}
			return pos
		case classASCIIRng:
			lo, hi := cls.neg0, cls.neg1
			const (
				ones = 0x0101010101010101
				high = 0x8080808080808080
			)
			addLo := uint64(128-lo) * ones
			addHi := uint64(127-hi) * ones
			//ekuma:bounded-chunk only called when limit-pos <= scanChunk
			for pos+8 <= limit {
				sub := s[pos : pos+8]
				w := uint64(sub[0]) | uint64(sub[1])<<8 | uint64(sub[2])<<16 | uint64(sub[3])<<24 |
					uint64(sub[4])<<32 | uint64(sub[5])<<40 | uint64(sub[6])<<48 | uint64(sub[7])<<56
				if r := ^((w + addLo) &^ (w + addHi)) & high; r != 0 {
					return pos + bits.TrailingZeros64(r)>>3
				}
				pos += 8
			}
			//ekuma:bounded-chunk only called when limit-pos <= scanChunk
			for pos < limit {
				b := s[pos]
				if b < lo || b > hi {
					break
				}
				pos++
			}
			return pos
		default:
			a0, a1 := cls.ascii[0], cls.ascii[1]
			//ekuma:bounded-chunk only called when limit-pos <= scanChunk
			for pos < limit {
				b := s[pos]
				var w uint64
				if b < 64 {
					w = a0
				} else {
					w = a1
				}
				if w&(1<<(b&63)) == 0 {
					break
				}
				pos++
			}
			return pos
		}
	}
	if in.n >= 0x80 {
		return pos
	}
	ch := byte(in.n)
	//ekuma:bounded-chunk only called when limit-pos <= scanChunk
	for pos < limit && s[pos] == ch {
		pos++
	}
	return pos
}

// runASCII is run specialized for pure-ASCII subjects.
func (m *Matcher) runASCII(prog *program, pos int) bool {
	caps := m.caps
	if m.dirty > 2 {
		c := caps[2:m.dirty]
		for i := range c {
			if m.steps--; m.steps <= 0 {
				m.poll()
			}
			c[i] = -1
		}
	}
	if len(caps) > 2 {
		m.dirty = len(caps)
	} else {
		m.dirty = 0
	}
	m.stack = m.stack[:0]
	m.looks = m.looks[:0]
	insts := prog.insts
	regs := m.regs
	uni := prog.unicode
	s := m.s
	steps := m.steps
	stepCost := prog.asciiStepCost
	if steps -= stepCost; steps <= 0 {
		m.poll()
		steps = m.steps
	}
	caps[0] = pos
	pc := 1
	for {
		in := &insts[pc]
		switch in.op {
		case iMatch:
			caps[1] = pos
			m.steps = steps
			return true
		case iChar:
			if in.back {
				if pos <= 0 || int32(s[pos-1]) != in.n {
					goto fail
				}
				pos--
			} else {
				if uint(pos) >= uint(len(s)) || int32(s[pos]) != in.n {
					goto fail
				}
				pos++
			}
			pc++
		case iSet:
			if in.back {
				if pos <= 0 {
					goto fail
				}
				b := s[pos-1]
				if in.cls.ascii[(b>>6)&1]&(1<<(b&63)) == 0 {
					goto fail
				}
				pos--
			} else {
				if uint(pos) >= uint(len(s)) {
					goto fail
				}
				b := s[pos]
				if in.cls.ascii[(b>>6)&1]&(1<<(b&63)) == 0 {
					goto fail
				}
				pos++
			}
			pc++
		case iFoldRun:
			m.steps = steps
			end, ok := m.foldRun(prog.ver, prog.runs[in.n], pos, in.back, prog.unicode)
			steps = m.steps
			if !ok {
				goto fail
			}
			pos = end
			pc++
		case iStr:
			lit := prog.strs[in.n]
			if len(lit) <= quickScan {
				if len(s)-pos < len(lit) || s[pos:pos+len(lit)] != lit {
					goto fail
				}
			} else if len(lit) <= scanChunk {
				if steps -= len(lit) + stepCost; steps <= 0 {
					m.poll()
					steps = m.steps
				}
				if len(s)-pos < len(lit) || s[pos:pos+len(lit)] != lit {
					goto fail
				}
			} else {
				m.steps = steps
				ok := m.hasPrefix(s[pos:], lit)
				steps = m.steps
				if !ok {
					goto fail
				}
				if steps -= stepCost; steps <= 0 {
					m.poll()
					steps = m.steps
				}
			}
			pos += len(lit)
			pc++
		case iJmp:
			if steps -= stepCost; steps <= 0 {
				m.poll()
				steps = m.steps
			}
			pc = int(in.x)
		case iSplit:
			if steps -= stepCost; steps <= 0 {
				m.poll()
				steps = m.steps
			}
			if !m.push(frame{kind: fChoice, pc: in.y, pos: pos}) {
				m.steps = steps
				return false
			}
			pc = int(in.x)
		case iSave:
			if old := caps[in.n]; old != pos {
				if !m.push(frame{kind: fCap, n: int(in.n), pos: old}) {
					m.steps = steps
					return false
				}
				caps[in.n] = pos
			}
			pc++
		case iLineStart:
			if pos != 0 {
				if in.n == 0 {
					goto fail
				}
				b := s[pos-1]
				if b != '\n' && b != '\r' {
					goto fail
				}
			}
			pc++
		case iLineEnd:
			if pos != len(s) {
				if in.n == 0 {
					goto fail
				}
				if in.n == 2 {
					if !atBufferEndASCII(s, pos) {
						goto fail
					}
				} else if b := s[pos]; b != '\n' && b != '\r' {
					goto fail
				}
			}
			pc++
		case iWordB:
			a := pos > 0 && wordASCII[(s[pos-1]>>6)&1]&(1<<(s[pos-1]&63)) != 0
			b := pos < len(s) && wordASCII[(s[pos]>>6)&1]&(1<<(s[pos]&63)) != 0
			if (a != b) == in.neg {
				goto fail
			}
			pc++
		case iBackref:
			m.steps = steps
			p, ok := m.backref(prog, in, pos, uni)
			steps = m.steps
			if !ok {
				goto fail
			}
			pos = p
			pc++
		case iLookStart:
			if steps -= stepCost; steps <= 0 {
				m.poll()
				steps = m.steps
			}
			m.pushLook(len(m.stack))
			if !m.push(frame{kind: fLook, pc: int32(pc), pos: pos}) {
				m.steps = steps
				return false
			}
			pc++
		case iLookEnd:
			if steps -= stepCost; steps <= 0 {
				m.poll()
				steps = m.steps
			}
			mark := m.looks[len(m.looks)-1]
			m.looks = m.looks[:len(m.looks)-1]
			start := &insts[in.x]
			pos = m.stack[mark].pos
			if start.neg {
				m.steps = steps
				m.unwind(mark)
				steps = m.steps
				goto fail
			}
			out := mark
			for _, f := range m.stack[mark+1:] {
				if steps--; steps <= 0 {
					m.poll()
					steps = m.steps
				}
				if f.kind == fCap || f.kind == fReg {
					m.stack[out] = f
					out++
				}
			}
			m.stack = m.stack[:out]
			pc = int(start.x)
		case iRepStart:
			if !m.setReg(int(in.n), 0) {
				m.steps = steps
				return false
			}
			pc++
		case iRepCheck:
			if steps -= stepCost; steps <= 0 {
				m.poll()
				steps = m.steps
			}
			c := regs[in.n]
			switch {
			case in.z != unbounded && c >= int(in.z):
				pc = int(in.x)
			case c < int(in.y):
				pc++
			case in.greedy:
				if !m.push(frame{kind: fChoice, pc: in.x, pos: pos}) {
					m.steps = steps
					return false
				}
				pc++
			default:
				if !m.push(frame{kind: fChoice, pc: int32(pc + 1), pos: pos}) {
					m.steps = steps
					return false
				}
				pc = int(in.x)
			}
		case iRepBody:
			m.steps = steps
			ok := m.markIteration(in, pos)
			steps = m.steps
			if !ok {
				return false
			}
			pc++
		case iRepEnd:
			if steps -= stepCost; steps <= 0 {
				m.poll()
				steps = m.steps
			}
			m.steps = steps
			ok := m.repEnd(in, pos)
			steps = m.steps
			if !ok {
				goto fail
			}
			pc = int(in.x)
		case iStar:
			if steps -= stepCost; steps <= 0 {
				m.poll()
				steps = m.steps
			}
			if len(s)-pos > scanChunk || !in.greedy {
				var pos2 int
				var ok bool
				if len(s)-pos > scanChunk {
					m.steps = steps
					pos2, ok = m.starLong(in, pc, pos, uni)
					steps = m.steps
				} else {
					pos2, ok = m.star(in, pc, s, pos, uni)
					if pos2-pos > quickScan {
						if steps -= pos2 - pos; steps <= 0 {
							m.poll()
							steps = m.steps
						}
					}
				}
				if int32(pc) == prog.parkPC && pos == caps[0] && pos2 > pos {
					m.parkPos = pos2
				}
				if !ok {
					goto fail
				}
				pos = pos2
				pc++
				continue
			}
			minCount, maxCount := int(in.x), int(in.y)
			limit := len(s)
			if maxCount != unbounded && maxCount < limit-pos {
				limit = pos + maxCount
			}
			hi := starASCIIScan(in, s, pos, limit)
			if hi-pos > quickScan {
				if steps -= hi - pos; steps <= 0 {
					m.poll()
					steps = m.steps
				}
			}
			if int32(pc) == prog.parkPC && pos == caps[0] && hi > pos {
				m.parkPos = hi
			}
			if hi-pos < minCount {
				goto fail
			}
			minPos := pos + minCount
			if maxCount != unbounded && maxCount == minCount {
				pos = minPos
				pc++
				continue
			}
			if in.drain == starDrainOmit {
				pos = hi
				pc++
				continue
			}
			if in.drain == starDrainRetryEntry {
				if hi > pos {
					if !m.push(frame{
						kind: fChoice,
						pc:   int32(pc + 1),
						pos:  pos,
					}) {
						m.steps = steps
						return false
					}
				}
				pos = hi
				pc++
				continue
			}
			if in.hasNextLit {
				target := in.nextLit
				searchEnd := min(hi+1, len(s))
				if minPos >= searchEnd {
					goto fail
				}
				var p int
				if s[searchEnd-1] == target {
					p = searchEnd - 1
				} else {
					if minPos == searchEnd-1 {
						goto fail
					}
					//ekuma:bounded-chunk scans chunks bounded by pollChunk inside polled matcher loop
					idx := strings.LastIndexByte(string(s[minPos:searchEnd-1]), target)
					if idx < 0 {
						goto fail
					}
					p = minPos + idx
				}
				if p > minPos {
					if !m.push(frame{kind: fStar, pc: int32(pc), pos: p, n: minPos}) {
						m.steps = steps
						return false
					}
				}
				pos = p
				pc++
				continue
			}
			if hi > minPos {
				if !m.push(frame{kind: fStar, pc: int32(pc), pos: hi, n: minPos}) {
					m.steps = steps
					return false
				}
			}
			pos = hi
			pc++
		case iNoASCII:
			goto fail
		case iAlt:
			if steps -= stepCost; steps <= 0 {
				m.poll()
				steps = m.steps
			}
			if uint(pos) >= uint(len(s)) {
				goto fail
			}
			target := prog.altTables[in.n][s[pos]]
			if target < 0 {
				goto fail
			}
			pc = int(target)
		}
		continue

	fail:
		for {
			if len(m.stack) == 0 {
				m.steps = steps
				if !m.overflow {
					m.dirty = 0
				}
				return false
			}
			if steps--; steps <= 0 {
				m.poll()
				steps = m.steps
			}
			f := m.stack[len(m.stack)-1]
			m.stack = m.stack[:len(m.stack)-1]
			switch f.kind {
			case fChoice:
				pc, pos = int(f.pc), f.pos
			case fCap:
				caps[f.n] = f.pos
				continue
			case fReg:
				regs[f.n] = f.pos
				continue
			case fLook:
				m.looks = m.looks[:len(m.looks)-1]
				start := &insts[f.pc]
				if !start.neg {
					continue
				}
				pc, pos = int(start.x), f.pos
			case fStar:
				if in := &insts[f.pc]; in.hasNextLit {
					target := in.nextLit
					if f.pos <= f.n {
						continue
					}
					idx := -1
					for hi := f.pos; hi > f.n; {
						lo := max(f.n, hi-scanChunk)
						scanned := hi - lo
						if scanned > quickScan {
							steps -= scanned
						}
						//ekuma:bounded-chunk scans chunks bounded by pollChunk inside polled matcher loop
						if j := strings.LastIndexByte(string(s[lo:hi]), target); j >= 0 {
							idx = (lo - f.n) + j
							break
						}
						hi = lo
						if hi > f.n && steps <= 0 {
							m.poll()
							steps = m.steps
						}
					}
					if idx < 0 {
						continue
					}
					p := f.n + idx
					if p > f.n {
						if !m.push(frame{kind: fStar, pc: f.pc, pos: p, n: f.n}) {
							continue
						}
					}
					pc, pos = int(f.pc)+1, p
				} else {
					p := f.pos - 1
					if p > f.n {
						if !m.push(frame{kind: fStar, pc: f.pc, pos: p, n: f.n}) {
							continue
						}
					}
					pc, pos = int(f.pc)+1, p
				}
			case fLazyStar:
				in := &insts[f.pc]
				if uint(f.pos) >= uint(len(s)) {
					continue
				}
				b := s[f.pos]
				if in.cls != nil {
					if in.cls.ascii[(b>>6)&1]&(1<<(b&63)) == 0 {
						continue
					}
				} else if int32(b) != in.n {
					continue
				}
				p := f.pos + 1
				if in.y == unbounded || f.n+1 < int(in.y) {
					if !m.push(frame{kind: fLazyStar, pc: f.pc, pos: p, n: f.n + 1}) {
						continue
					}
				}
				pc, pos = int(f.pc)+1, p
			case fRepSkip:
				nextPC, nextPos, ok := m.repSkipBacktrack(f)
				if !ok {
					continue
				}
				pc, pos = nextPC, nextPos
			}
			if stepCost > 1 {
				if steps -= stepCost - 1; steps <= 0 {
					m.poll()
					steps = m.steps
				}
			}
			break
		}
	}
}

func (m *Matcher) hasPrefix(s, prefix wtf8.String) bool {
	if len(s) < len(prefix) {
		return false
	}
	if len(prefix) <= scanChunk {
		m.chargeScan(len(prefix))
		return s[:len(prefix)] == prefix
	}
	var last int
	for off := 0; off < len(prefix); {
		if off > 0 {
			m.poll()
		}
		chunk := min(scanChunk, len(prefix)-off)
		end := off + chunk
		if s[off:end] != prefix[off:end] {
			m.chargeScan(chunk)
			return false
		}
		last = chunk
		off = end
	}
	m.chargeScan(last)
	return true
}

// The registers of a loop: regs[n] is the count. The start of the current iteration is kept
// in regs[nregs+n] encoded as:
//   - pos << 1 (>= 0, bit 0 == 0): first outcome O_1 of the current iteration has not reached iRepEnd yet;
//   - ^(pos << 1) (< 0, bit 0 of ^raw == 0): O_1 has reached iRepEnd, no other outcome has;
//   - (pos << 1) | 1 (>= 0, bit 0 == 1): O_1 and at least one other outcome have reached iRepEnd;
//   - ^((pos << 1) | 1) (< 0, bit 0 of ^raw == 1): skip O_1 once during fRepSkip replay.

func (m *Matcher) markIteration(in *inst, pos int) bool {
	for i := int(in.y); i < int(in.z); i++ {
		if m.steps--; m.steps <= 0 {
			m.poll()
		}
		if m.caps[i] >= 0 {
			if !m.setCap(i, -1) {
				return false
			}
		}
	}
	return m.setReg(len(m.regs)/2+int(in.n), pos<<1)
}

func (m *Matcher) repEnd(in *inst, pos int) bool {
	r := int(in.n)
	startReg := len(m.regs)/2 + r
	raw := m.regs[startReg]
	var startPos int
	first := false
	if raw >= 0 {
		startPos = raw >> 1
		first = raw&1 == 0
	} else {
		inv := ^raw
		if inv&1 != 0 {
			// Replaying a skipped mandatory iteration: discard the duplicate first outcome O_1.
			m.regs[startReg] = ^(inv &^ 1)
			return false
		}
		startPos = inv >> 1
	}
	c := m.regs[r]
	if c >= int(in.y) && pos == startPos {
		return false
	}
	if first {
		m.regs[startReg] = ^(startPos << 1)
		if c < int(in.y)-1 && pos == startPos {
			// Scan back to markIteration's fReg(startReg) to see whether sub left any choices.
			bodyMark := len(m.stack)
			hasChoice := false
			for i, f := range slices.Backward(m.stack) {
				if m.steps--; m.steps <= 0 {
					m.poll()
				}
				if f.kind == fReg && f.n == startReg {
					bodyMark = i + 1
					break
				}
				if f.kind != fCap && f.kind != fReg {
					hasChoice = true
				}
			}
			if !hasChoice {
				// sub has only this single zero-width outcome; remaining mandatory iterations repeat it identically.
				return m.setReg(r, int(in.y))
			}
			// sub has backtracking choices: fast-forward the mandatory count to min and splice a
			// compact fRepSkip frame below sub's own frames so backtracking replays iterations
			// min-1..c+1 (skipping O_1) before unwinding iteration c.
			tailLen := len(m.stack) - bodyMark
			if len(m.stack)+2 > cap(m.stack) {
				if !m.growStack(len(m.stack) + 2) {
					return false
				}
			}
			m.stack = m.stack[:len(m.stack)+2]
			//ekuma:bounded-bulk bounded by m.maxStack (defaultMaxStack = 2<<20 frames) after polled backward scan
			copy(m.stack[bodyMark+2:], m.stack[bodyMark:bodyMark+tailLen])
			m.stack[bodyMark] = frame{kind: fReg, n: r, pos: c}
			m.stack[bodyMark+1] = frame{kind: fRepSkip, pc: in.x, pos: startPos, n: int(in.y) - 1}
			m.regs[r] = int(in.y) - 1
			return m.setReg(r, int(in.y))
		}
	} else if raw < 0 {
		// Record that a non-O_1 outcome reached iRepEnd so an enclosing fRepSkip knows earlier
		// mandatory iterations may also produce non-O_1 outcomes.
		m.regs[startReg] = (startPos << 1) | 1
	}
	if c < math.MaxInt32 {
		return m.setReg(r, c+1)
	}
	return true
}

func (m *Matcher) repSkipBacktrack(f frame) (pc, pos int, ok bool) {
	base := m.stack[len(m.stack)-1]
	r, lo := base.n, base.pos
	if f.n <= lo {
		return 0, 0, false
	}
	startReg := len(m.regs)/2 + r
	if m.regs[startReg] < 0 {
		// No outcome other than O_1 reached iRepEnd in this iteration, so no earlier
		// mandatory iteration at the same position can reach iRepEnd either.
		return 0, 0, false
	}
	nextN := f.n - 1
	if !m.push(frame{kind: fRepSkip, pc: f.pc, pos: f.pos, n: nextN}) {
		return 0, 0, false
	}
	m.regs[r] = nextN
	m.regs[startReg] = ^((f.pos << 1) | 1)
	return int(f.pc) + 2, f.pos, true
}

// unwind pops the frames down to and including the frame at mark, undoing their effects.
func (m *Matcher) unwind(mark int) {
	for len(m.stack) > mark {
		if m.steps--; m.steps <= 0 {
			m.poll()
		}
		f := m.stack[len(m.stack)-1]
		m.stack = m.stack[:len(m.stack)-1]
		switch f.kind {
		case fCap:
			m.caps[f.n] = f.pos
		case fReg:
			m.regs[f.n] = f.pos
		case fLook:
			if len(m.stack) > mark {
				m.looks = m.looks[:len(m.looks)-1]
			}
		}
	}
}

// oneChar matches the single character of the iStar in at pos.
func (m *Matcher) oneChar(in *inst, pos int, uni bool) (int, bool) {
	s := m.s
	var r rune
	var p int
	if pos < len(s) && s[pos] < 0x80 {
		r, p = rune(s[pos]), pos+1
	} else {
		r, p = m.next(pos, uni)
		if p < 0 {
			return 0, false
		}
	}
	if in.cls != nil {
		if !in.cls.has(r) {
			return 0, false
		}
	} else if r != rune(in.n) {
		return 0, false
	}
	return p, true
}

// star runs the iStar in at pc from pos. It returns the position that it reached, also when it
// fails. s is the subject, or a part from its start that the characters that in can give back
// must start in.
func (m *Matcher) star(in *inst, pc int, s wtf8.String, pos int, uni bool) (int, bool) {
	minCount, maxCount := int(in.x), int(in.y)
	//ekuma:bounded-chunk only called when len(s)-pos <= scanChunk and repetition bounds <= scanChunk
	for range minCount {
		p, ok := m.oneChar(in, pos, uni)
		if !ok {
			return pos, false
		}
		pos = p
	}
	if maxCount != unbounded && maxCount == minCount {
		return pos, true
	}
	if !in.greedy {
		if pos < len(s) {
			if !m.push(frame{kind: fLazyStar, pc: int32(pc), pos: pos, n: minCount}) {
				return pos, false
			}
		}
		return pos, true
	}
	minPos := pos
	n := minCount
	if m.ascii {
		limit := len(s)
		if maxCount != unbounded && maxCount-n < limit-pos {
			limit = pos + (maxCount - n)
		}
		pos = starASCIIScan(in, s, pos, limit)
	} else if in.cls != nil {
		cls := in.cls
		set := cls.set
		// lo and hi bound the range of the set that held the last character. Consecutive
		// characters are usually in the same range.
		lo, hi := rune(1), rune(0)
		//ekuma:bounded-chunk only called when len(s)-pos <= scanChunk and repetition bounds <= scanChunk
		for pos < len(s) && (maxCount == unbounded || n < maxCount) {
			b := s[pos]
			if b < 0x80 {
				if cls.ascii[b>>6]&(1<<(b&63)) == 0 {
					break
				}
				pos++
				n++
				continue
			}
			var r rune
			var p int
			switch {
			case b >= 0xC0 && b < 0xE0 && pos+1 < len(s):
				r, p = rune(b&0x1F)<<6|rune(s[pos+1]&0x3F), pos+2
			case b >= 0xE0 && b < 0xF0 && pos+2 < len(s):
				r, p = rune(b&0x0F)<<12|rune(s[pos+1]&0x3F)<<6|rune(s[pos+2]&0x3F), pos+3
			case b >= 0xF0 && uni && pos+3 < len(s):
				r, p = decode4(s[pos:]), pos+4
			default:
				r, p = m.next(pos, uni)
			}
			if r < lo || r > hi {
				i := set.find(r)
				if i < 0 {
					break
				}
				lo, hi = set[i], set[i+1]
			}
			pos = p
			n++
		}
	} else {
		//ekuma:bounded-chunk only called when len(s)-pos <= scanChunk and repetition bounds <= scanChunk
		for pos < len(s) && (maxCount == unbounded || n < maxCount) {
			p, ok := m.oneChar(in, pos, uni)
			if !ok {
				break
			}
			pos = p
			n++
		}
	}
	if pos > minPos {
		switch in.drain {
		case starDrainFull:
			if !m.push(frame{kind: fStar, pc: int32(pc), pos: pos, n: minPos}) {
				return pos, false
			}
		case starDrainRetryEntry:
			if !m.push(frame{
				kind: fChoice,
				pc:   int32(pc + 1),
				pos:  minPos,
			}) {
				return pos, false
			}
		}
	}
	return pos, true
}

// starLong is star for a long rest of the subject. It checks for an interruption now and then.
func (m *Matcher) starLong(in *inst, pc, pos int, uni bool) (int, bool) {
	s := m.s
	if int(in.x) > scanChunk || in.y != unbounded && int(in.y) > scanChunk {
		return m.starCounted(in, pc, pos, uni)
	}
	if in.y != unbounded || !in.greedy {
		pos2, ok := m.star(in, pc, s, pos, uni)
		if pos2-pos > quickScan {
			m.steps -= pos2 - pos
		}
		return pos2, ok
	}
	entryPos := pos
	lastStart := pos
	stop := pos + min(scanChunk, len(s)-pos)
	firstIn := *in
	if firstIn.drain == starDrainRetryEntry {
		firstIn.drain = starDrainOmit
	}
	pos, ok := m.star(&firstIn, pc, s[:stop], pos, uni)
	// Each part has a frame of its own, which gives back the characters of the part.
	rest := firstIn
	rest.x = 0
	for ok && pos >= stop && pos < len(s) {
		m.poll()
		lastStart = pos
		stop = pos + min(scanChunk, len(s)-pos)
		pos, ok = m.star(&rest, pc, s[:stop], pos, uni)
	}
	if ok && in.drain == starDrainRetryEntry && pos > entryPos {
		if !m.push(frame{
			kind: fChoice,
			pc:   int32(pc + 1),
			pos:  entryPos,
		}) {
			return pos, false
		}
	}
	if pos-lastStart > quickScan {
		m.steps -= pos - lastStart
	}
	return pos, ok
}

// starCounted is star for large bounds. It counts each character as a step.
func (m *Matcher) starCounted(in *inst, pc, pos int, uni bool) (int, bool) {
	minCount, maxCount := int(in.x), int(in.y)
	minPos := pos
	for n := 0; maxCount == unbounded || n < maxCount; n++ {
		if n == minCount {
			minPos = pos
			if !in.greedy {
				if pos < len(m.s) {
					if !m.push(frame{kind: fLazyStar, pc: int32(pc), pos: pos, n: n}) {
						return pos, false
					}
				}
				return pos, true
			}
		}
		if m.steps--; m.steps <= 0 {
			m.poll()
		}
		p, ok := m.oneChar(in, pos, uni)
		if !ok {
			if n < minCount {
				return pos, false
			}
			break
		}
		pos = p
	}
	if maxCount != minCount && pos > minPos {
		switch in.drain {
		case starDrainFull:
			if !m.push(frame{kind: fStar, pc: int32(pc), pos: pos, n: minPos}) {
				return pos, false
			}
		case starDrainRetryEntry:
			if !m.push(frame{
				kind: fChoice,
				pc:   int32(pc + 1),
				pos:  minPos,
			}) {
				return pos, false
			}
		}
	}
	return pos, true
}

func canonRune(ver unicodeversion.Version, uni bool, c rune) rune {
	if uni {
		return canonUnicode(ver, c)
	}
	return canonUCS2(ver, c)
}

func (m *Matcher) foldRun(ver unicodeversion.Version, run []rune, pos int, back, uni bool) (int, bool) {
	if back {
		if pos < len(run) {
			return 0, false
		}
	} else if len(m.s)-pos < len(run) {
		return 0, false
	}
	for i := range run {
		if m.steps--; m.steps <= 0 {
			m.poll()
		}
		var r, want rune
		if back {
			want = run[len(run)-1-i]
			r, pos = m.prev(pos, uni)
		} else {
			want = run[i]
			r, pos = m.next(pos, uni)
		}
		if pos < 0 || r != want && canonRune(ver, uni, r) != canonRune(ver, uni, want) {
			return 0, false
		}
	}
	return pos, true
}

func (m *Matcher) backref(prog *program, in *inst, pos int, uni bool) (int, bool) {
	refs := prog.refs[in.n]
	start, end := -1, -1
	if len(refs) == 1 {
		g := refs[0]
		if a, b := m.caps[2*g], m.caps[2*g+1]; a >= 0 && b >= 0 {
			start, end = a, b
		}
	} else {
		for _, g := range refs {
			if m.steps--; m.steps <= 0 {
				m.poll()
			}
			if a, b := m.caps[2*g], m.caps[2*g+1]; a >= 0 && b >= 0 {
				start, end = a, b
				break
			}
		}
	}
	if start < 0 {
		return pos, true
	}
	s := m.s
	if !in.fold && !in.back && !m.isMiddle(start) && !m.isMiddle(end) && !m.isMiddle(pos) &&
		!endsWithHighSurrogate(s[start:end]) && !startsWithLowSurrogate(s[start:end]) {
		// Whole characters compare equal exactly when their bytes do.
		n := end - start
		if pos+n > len(s) {
			return 0, false
		}
		if n <= scanChunk {
			if m.steps -= n; m.steps <= 0 {
				m.poll()
			}
			//ekuma:bounded-chunk n <= scanChunk (256 KiB) with m.steps charged above
			if s[pos:pos+n] == s[start:end] {
				return pos + n, true
			}
			return 0, false
		}
		for off := 0; off < n; {
			chunk := min(n-off, scanChunk)
			if m.steps -= chunk; m.steps <= 0 {
				m.poll()
			}
			//ekuma:bounded-chunk chunk <= scanChunk (256 KiB) with m.steps charged above
			if s[pos+off:pos+off+chunk] != s[start+off:start+off+chunk] {
				return 0, false
			}
			off += chunk
		}
		return pos + n, true
	}
	if in.back {
		q := end
		for q > start {
			if m.steps--; m.steps <= 0 {
				m.poll()
			}
			a, qa := m.prev(q, uni)
			b, pb := m.prev(pos, uni)
			if pb < 0 || a != b && (!in.fold || canonRune(prog.ver, uni, a) != canonRune(prog.ver, uni, b)) {
				return 0, false
			}
			q, pos = qa, pb
		}
		return pos, true
	}
	q := start
	for q < end {
		if m.steps--; m.steps <= 0 {
			m.poll()
		}
		a, qa := m.next(q, uni)
		b, pb := m.next(pos, uni)
		if pb < 0 || a != b && (!in.fold || canonRune(prog.ver, uni, a) != canonRune(prog.ver, uni, b)) {
			return 0, false
		}
		q, pos = qa, pb
	}
	return pos, true
}

func endsWithHighSurrogate(s wtf8.String) bool {
	n := len(s)
	return n >= 3 && s[n-3] == 0xED && s[n-2] >= 0xA0 && s[n-2] < 0xB0
}

func startsWithLowSurrogate(s wtf8.String) bool {
	return len(s) >= 3 && s[0] == 0xED && s[1] >= 0xB0
}

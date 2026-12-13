// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package datetime

import (
	"encoding/binary"
	"errors"
	"math"
	"slices"

	"github.com/hajimehoshi/ekuma/internal/numconv"
)

// ErrInvalidTZif reports malformed TZif or POSIX TZ footer data.
var ErrInvalidTZif = errors.New("datetime: invalid TZif data")

type tzifZoneType struct {
	name   string
	offset ExactOffsetSec
	isDST  bool
}

type tzifTransition struct {
	when  int64
	index uint8
}

type posixRuleKind uint8

const (
	posixRuleNone posixRuleKind = iota
	posixRuleJulian
	posixRuleZeroJulian
	posixRuleMonthWeek
)

type posixRuleDate struct {
	kind  posixRuleKind
	day   int
	month int
	week  int
	wday  int
	time  int
}

type posixTZ struct {
	stdName   string
	stdOffset ExactOffsetSec
	rawStdOff int
	hasDST    bool
	dstName   string
	dstOffset ExactOffsetSec
	rawDstOff int
	start     posixRuleDate
	end       posixRuleDate
}

// tzifZone evaluates time zone rules directly from parsed RFC 9636 TZif data.
type tzifZone struct {
	name        string
	types       []tzifZoneType
	transitions []tzifTransition
	extend      *posixTZ
}

// ParseTZif parses an RFC 9636 TZif binary payload (version 1, 2, 3, or 4) into a [Zone].
func ParseTZif(data []byte) (Zone, error) {
	return parseTZif("", data)
}

func parseTZif(name string, data []byte) (*tzifZone, error) {
	if len(data) < 44 || string(data[:4]) != "TZif" {
		return nil, ErrInvalidTZif
	}
	version := data[4]
	switch version {
	case 0, '2', '3', '4':
	default:
		return nil, ErrInvalidTZif
	}

	if version == 0 {
		z, err := parseTZifBlock(data, false)
		if err != nil {
			return nil, err
		}
		z.name = name
		return z, nil
	}

	// Skip the v1 32-bit header and data block to reach the 64-bit block.
	v1End, err := tzifBlockEnd(data, false)
	if err != nil {
		return nil, err
	}
	if v1End+44 > len(data) || string(data[v1End:v1End+4]) != "TZif" {
		return nil, ErrInvalidTZif
	}
	switch data[v1End+4] {
	case '2', '3', '4':
	default:
		return nil, ErrInvalidTZif
	}
	z, err := parseTZifBlock(data[v1End:], true)
	if err != nil {
		return nil, err
	}
	z.name = name
	return z, nil
}

func readTZifCount(b []byte) (int, bool) {
	v := binary.BigEndian.Uint32(b)
	if v > math.MaxInt32 {
		return 0, false
	}
	return int(int32(v)), true
}

func tzifHeaderCounts(data []byte) (isutcnt, isstdcnt, leapcnt, timecnt, typecnt, charcnt int, ok bool) {
	if len(data) < 44 {
		return 0, 0, 0, 0, 0, 0, false
	}
	var ok0, ok1, ok2, ok3, ok4, ok5 bool
	isutcnt, ok0 = readTZifCount(data[20:24])
	isstdcnt, ok1 = readTZifCount(data[24:28])
	leapcnt, ok2 = readTZifCount(data[28:32])
	timecnt, ok3 = readTZifCount(data[32:36])
	typecnt, ok4 = readTZifCount(data[36:40])
	charcnt, ok5 = readTZifCount(data[40:44])
	if !ok0 || !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
		return 0, 0, 0, 0, 0, 0, false
	}
	if typecnt == 0 || charcnt == 0 {
		return 0, 0, 0, 0, 0, 0, false
	}
	if (isutcnt != 0 && isutcnt != typecnt) || (isstdcnt != 0 && isstdcnt != typecnt) {
		return 0, 0, 0, 0, 0, 0, false
	}
	return isutcnt, isstdcnt, leapcnt, timecnt, typecnt, charcnt, true
}

func consumeTZifSection(rem, count, elemSize int) (int, bool) {
	if count > rem/elemSize {
		return 0, false
	}
	return rem - count*elemSize, true
}

func tzifBlockEnd(data []byte, is64 bool) (int, error) {
	isutcnt, isstdcnt, leapcnt, timecnt, typecnt, charcnt, ok := tzifHeaderCounts(data)
	if !ok {
		return 0, ErrInvalidTZif
	}
	timeSize := 4
	leapSize := 8
	if is64 {
		timeSize = 8
		leapSize = 12
	}
	rem := len(data) - 44
	for _, sec := range [6][2]int{
		{timecnt, timeSize + 1},
		{typecnt, 6},
		{charcnt, 1},
		{leapcnt, leapSize},
		{isstdcnt, 1},
		{isutcnt, 1},
	} {
		var ok bool
		rem, ok = consumeTZifSection(rem, sec[0], sec[1])
		if !ok {
			return 0, ErrInvalidTZif
		}
	}
	return len(data) - rem, nil
}

func parseTZifBlock(data []byte, is64 bool) (*tzifZone, error) {
	isutcnt, isstdcnt, leapcnt, timecnt, typecnt, charcnt, ok := tzifHeaderCounts(data)
	if !ok {
		return nil, ErrInvalidTZif
	}
	blockEnd, err := tzifBlockEnd(data, is64)
	if err != nil {
		return nil, err
	}
	// Reject absurdly large type tables (indices are uint8).
	if typecnt > 256 {
		return nil, ErrInvalidTZif
	}

	be := binary.BigEndian
	pos := 44

	transitions := make([]tzifTransition, timecnt)
	if is64 {
		for i := range transitions {
			transitions[i].when = int64(be.Uint64(data[pos : pos+8]))
			pos += 8
		}
	} else {
		for i := range transitions {
			transitions[i].when = int64(int32(be.Uint32(data[pos : pos+4])))
			pos += 4
		}
	}
	// Transition times must be strictly ascending.
	for i := 1; i < len(transitions); i++ {
		if transitions[i].when <= transitions[i-1].when {
			return nil, ErrInvalidTZif
		}
	}
	for i := range transitions {
		idx := data[pos]
		pos++
		if int(idx) >= typecnt {
			return nil, ErrInvalidTZif
		}
		transitions[i].index = idx
	}

	ttinfoStart := pos
	pos += typecnt * 6
	abbrev := data[pos : pos+charcnt]
	pos += charcnt

	types := make([]tzifZoneType, typecnt)
	for i := range types {
		off := ttinfoStart + i*6
		rawOff := int(int32(be.Uint32(data[off : off+4])))
		isDST := data[off+4] != 0
		desigIdx := int(data[off+5])
		if desigIdx >= len(abbrev) {
			return nil, ErrInvalidTZif
		}
		name := readCString(abbrev[desigIdx:])
		exact, valid := NewExactOffsetSec(rawOff)
		if !valid {
			name = "UTC"
			exact = 0
		}
		types[i] = tzifZoneType{
			name:   name,
			offset: exact,
			isDST:  isDST,
		}
	}

	_ = leapcnt
	_ = isstdcnt
	_ = isutcnt

	var extend *posixTZ
	if is64 && blockEnd < len(data) {
		footer := data[blockEnd:]
		if len(footer) < 2 || footer[0] != '\n' || footer[len(footer)-1] != '\n' {
			return nil, ErrInvalidTZif
		}
		tzStr := string(footer[1 : len(footer)-1])
		if tzStr != "" {
			var err error
			extend, err = parsePOSIXTZ(tzStr)
			if err != nil {
				return nil, err
			}
		}
	}

	return &tzifZone{
		types:       types,
		transitions: transitions,
		extend:      extend,
	}, nil
}

func readCString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

func parsePOSIXTZ(s string) (*posixTZ, error) {
	stdName, rest, ok := parsePOSIXName(s)
	if !ok {
		return nil, ErrInvalidTZif
	}
	rawStdOff, rest, ok := parsePOSIXOffset(rest)
	if !ok {
		return nil, ErrInvalidTZif
	}
	stdOff, validStd := NewExactOffsetSec(rawStdOff)
	if !validStd {
		stdName = "UTC"
		stdOff = 0
	}

	p := &posixTZ{
		stdName:   stdName,
		stdOffset: stdOff,
		rawStdOff: rawStdOff,
	}
	if rest == "" {
		return p, nil
	}

	dstName, rest, ok := parsePOSIXName(rest)
	if !ok {
		return nil, ErrInvalidTZif
	}
	rawDstOff := rawStdOff + 3600
	if rest != "" && rest[0] != ',' {
		rawDstOff, rest, ok = parsePOSIXOffset(rest)
		if !ok {
			return nil, ErrInvalidTZif
		}
	}
	dstOff, validDst := NewExactOffsetSec(rawDstOff)
	if !validDst {
		dstName = "UTC"
		dstOff = 0
	}
	p.hasDST = true
	p.dstName = dstName
	p.dstOffset = dstOff
	p.rawDstOff = rawDstOff

	if rest == "" {
		// Default US DST rule when DST designation is given without explicit dates.
		p.start = posixRuleDate{
			kind:  posixRuleMonthWeek,
			month: 3,
			week:  2,
			wday:  0,
			time:  2 * 3600,
		}
		p.end = posixRuleDate{
			kind:  posixRuleMonthWeek,
			month: 11,
			week:  1,
			wday:  0,
			time:  2 * 3600,
		}
		return p, nil
	}

	if rest[0] != ',' {
		return nil, ErrInvalidTZif
	}
	startRule, rest, ok := parsePOSIXRuleDate(rest[1:])
	if !ok || rest == "" || rest[0] != ',' {
		return nil, ErrInvalidTZif
	}
	endRule, rest, ok := parsePOSIXRuleDate(rest[1:])
	if !ok || rest != "" {
		return nil, ErrInvalidTZif
	}
	p.start = startRule
	p.end = endRule
	return p, nil
}

func parsePOSIXName(s string) (name, rest string, ok bool) {
	if s == "" {
		return "", "", false
	}
	if s[0] == '<' {
		for i := 1; i < len(s); i++ {
			c := s[i]
			if c == '>' {
				if i < 2 {
					return "", "", false
				}
				return s[1:i], s[i+1:], true
			}
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '+' || c == '-') {
				return "", "", false
			}
		}
		return "", "", false
	}
	i := 0
	for i < len(s) && ((s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z')) {
		i++
	}
	if i < 3 {
		return "", "", false
	}
	return s[:i], s[i:], true
}

// parsePOSIXOffset parses a POSIX TZ offset [+-]hh[:mm[:ss]] and returns east-of-UTC seconds.
func parsePOSIXOffset(s string) (eastSec int, rest string, ok bool) {
	// POSIX TZ sign is inverted: '+' is west of UTC (negative east-of-UTC), '-' is east.
	sign := -1
	if s != "" {
		switch s[0] {
		case '+':
			s = s[1:]
		case '-':
			sign = 1
			s = s[1:]
		}
	}
	h, rest, ok := parsePOSIXInt(s, 1, 2)
	if !ok {
		return 0, "", false
	}
	sec := h * 3600
	if rest != "" && rest[0] == ':' {
		var m int
		m, rest, ok = parsePOSIXInt(rest[1:], 1, 2)
		if !ok || m >= 60 {
			return 0, "", false
		}
		sec += m * 60
		if rest != "" && rest[0] == ':' {
			var sc int
			sc, rest, ok = parsePOSIXInt(rest[1:], 1, 2)
			if !ok || sc >= 60 {
				return 0, "", false
			}
			sec += sc
		}
	}
	return sign * sec, rest, true
}

func parsePOSIXRuleTime(s string) (sec int, rest string, ok bool) {
	sign := 1
	if s != "" {
		switch s[0] {
		case '+':
			s = s[1:]
		case '-':
			sign = -1
			s = s[1:]
		}
	}
	h, rest, ok := parsePOSIXInt(s, 1, 3)
	if !ok || h > 167 {
		return 0, "", false
	}
	total := h * 3600
	if rest != "" && rest[0] == ':' {
		var m int
		m, rest, ok = parsePOSIXInt(rest[1:], 1, 2)
		if !ok || m >= 60 {
			return 0, "", false
		}
		total += m * 60
		if rest != "" && rest[0] == ':' {
			var sc int
			sc, rest, ok = parsePOSIXInt(rest[1:], 1, 2)
			if !ok || sc >= 60 {
				return 0, "", false
			}
			total += sc
		}
	}
	return sign * total, rest, true
}

func parsePOSIXRuleDate(s string) (r posixRuleDate, rest string, ok bool) {
	if s == "" {
		return posixRuleDate{}, "", false
	}
	switch s[0] {
	case 'J':
		d, rem, ok := parsePOSIXInt(s[1:], 1, 3)
		if !ok || d < 1 || d > 365 {
			return posixRuleDate{}, "", false
		}
		r = posixRuleDate{
			kind: posixRuleJulian,
			day:  d,
		}
		rest = rem
	case 'M':
		m, rem, ok := parsePOSIXInt(s[1:], 1, 2)
		if !ok || m < 1 || m > 12 || rem == "" || rem[0] != '.' {
			return posixRuleDate{}, "", false
		}
		w, rem, ok := parsePOSIXInt(rem[1:], 1, 1)
		if !ok || w < 1 || w > 5 || rem == "" || rem[0] != '.' {
			return posixRuleDate{}, "", false
		}
		d, rem, ok := parsePOSIXInt(rem[1:], 1, 1)
		if !ok || d < 0 || d > 6 {
			return posixRuleDate{}, "", false
		}
		r = posixRuleDate{
			kind:  posixRuleMonthWeek,
			month: m,
			week:  w,
			wday:  d,
		}
		rest = rem
	default:
		d, rem, ok := parsePOSIXInt(s, 1, 3)
		if !ok || d < 0 || d > 365 {
			return posixRuleDate{}, "", false
		}
		r = posixRuleDate{
			kind: posixRuleZeroJulian,
			day:  d,
		}
		rest = rem
	}

	if rest != "" && rest[0] == '/' {
		t, rem, ok := parsePOSIXRuleTime(rest[1:])
		if !ok {
			return posixRuleDate{}, "", false
		}
		r.time = t
		rest = rem
	} else {
		r.time = 2 * 3600
	}
	return r, rest, true
}

func parsePOSIXInt(s string, minDigits, maxDigits int) (n int, rest string, ok bool) {
	i := 0
	for i < len(s) && i < maxDigits && s[i] >= '0' && s[i] <= '9' {
		n = n*10 + int(s[i]-'0')
		i++
	}
	if i < minDigits {
		return 0, "", false
	}
	return n, s[i:], true
}

func floorDiv64(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func isGregorianLeapYear(year int64) bool {
	return year%4 == 0 && (year%100 != 0 || year%400 == 0)
}

func daysBeforeGregorianYear(year int64) int64 {
	return 365*(year-1970) + floorDiv64(year-1969, 4) - floorDiv64(year-1901, 100) + floorDiv64(year-1601, 400)
}

func gregorianYearFromUnixSec(sec int64) int64 {
	days := floorDiv64(sec, 86400)
	year := 1970 + floorDiv64(days*400, 146097)
	for daysBeforeGregorianYear(year) > days {
		year--
	}
	for daysBeforeGregorianYear(year+1) <= days {
		year++
	}
	return year
}

var gregorianDaysBeforeMonth = [12]int{0, 31, 59, 90, 120, 151, 181, 212, 243, 273, 304, 334}
var gregorianMonthLengths = [12]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

func (r posixRuleDate) utcSec(year int64, offsetSec int) int64 {
	leap := isGregorianLeapYear(year)
	var dayNum int64
	switch r.kind {
	case posixRuleJulian:
		d := r.day - 1
		if leap && r.day >= 60 {
			d++
		}
		dayNum = daysBeforeGregorianYear(year) + int64(d)
	case posixRuleZeroJulian:
		dayNum = daysBeforeGregorianYear(year) + int64(r.day)
	case posixRuleMonthWeek:
		m := r.month - 1
		before := gregorianDaysBeforeMonth[m]
		if leap && m >= 2 {
			before++
		}
		mlen := gregorianMonthLengths[m]
		if leap && m == 1 {
			mlen = 29
		}
		monthStart := daysBeforeGregorianYear(year) + int64(before)
		// 1970-01-01 (day 0) was Thursday (4).
		firstWday := (monthStart + 4) % 7
		if firstWday < 0 {
			firstWday += 7
		}
		delta := (int64(r.wday) - firstWday + 7) % 7
		dom := delta + int64(r.week-1)*7
		if dom >= int64(mlen) {
			dom -= 7
		}
		dayNum = monthStart + dom
	}
	return dayNum*86400 + int64(r.time) - int64(offsetSec)
}

func (p *posixTZ) yearBounds(year int64) (start, end int64) {
	return p.start.utcSec(year, p.rawStdOff), p.end.utcSec(year, p.rawDstOff)
}

// lookup returns the offset, name, and DST status of p at sec, along with the half-open
// interval [lo, hi) during which this state holds (hasLo/hasHi are false when unbounded).
func (p *posixTZ) lookup(sec int64) (name string, offset ExactOffsetSec, isDST bool, lo, hi int64, hasLo, hasHi bool) {
	if !p.hasDST {
		return p.stdName, p.stdOffset, false, 0, 0, false, false
	}

	year := gregorianYearFromUnixSec(sec)
	s0, e0 := p.yearBounds(year)
	if s0 == e0 {
		return p.stdName, p.stdOffset, false, 0, 0, false, false
	}

	if s0 < e0 {
		// Northern hemisphere: DST holds on each [start(y), end(y)), merged when adjacent/overlapping.
		// Find the year y whose [start(y), end(y)) contains sec, or the gap between end(y-1) and start(y).
		for y := year - 2; y <= year+2; y++ {
			sy, ey := p.yearBounds(y)
			if sec < sy {
				// sec is in the STD gap before start(y), after end(y-1) (or earlier if empty).
				prevEnd := p.end.utcSec(y-1, p.rawDstOff)
				if prevEnd < sy {
					return p.stdName, p.stdOffset, false, prevEnd, sy, true, true
				}
				// prevEnd >= sy means y-1 merged into y; sec < sy should have been caught by y-1.
				continue
			}
			if sec < ey {
				// sec is in DST [sy, ey). Merge backwards and forwards across touching/overlapping years.
				lo, hasLo = sy, true
				for py := y - 1; py >= y-8; py-- {
					psy, pey := p.yearBounds(py)
					if pey < lo {
						break
					}
					lo = min(lo, psy)
					if py == y-8 {
						hasLo = false
					}
				}
				hi, hasHi = ey, true
				for ny := y + 1; ny <= y+8; ny++ {
					nsy, ney := p.yearBounds(ny)
					if nsy > hi {
						break
					}
					hi = max(hi, ney)
					if ny == y+8 {
						hasHi = false
					}
				}
				return p.dstName, p.dstOffset, true, lo, hi, hasLo, hasHi
			}
		}
		return p.stdName, p.stdOffset, false, 0, 0, false, false
	}

	// Southern hemisphere: STD holds on each [end(y), start(y)), merged when adjacent/overlapping.
	for y := year - 2; y <= year+2; y++ {
		sy, ey := p.yearBounds(y)
		if sec < ey {
			// sec is in the DST gap before end(y), after start(y-1).
			prevStart := p.start.utcSec(y-1, p.rawStdOff)
			if prevStart < ey {
				return p.dstName, p.dstOffset, true, prevStart, ey, true, true
			}
			continue
		}
		if sec < sy {
			// sec is in STD [ey, sy). Merge backwards and forwards across touching/overlapping years.
			lo, hasLo = ey, true
			for py := y - 1; py >= y-8; py-- {
				psy, pey := p.yearBounds(py)
				if psy < lo {
					break
				}
				lo = min(lo, pey)
				if py == y-8 {
					hasLo = false
				}
			}
			hi, hasHi = sy, true
			for ny := y + 1; ny <= y+8; ny++ {
				nsy, ney := p.yearBounds(ny)
				if ney > hi {
					break
				}
				hi = max(hi, nsy)
				if ny == y+8 {
					hasHi = false
				}
			}
			return p.stdName, p.stdOffset, false, lo, hi, hasLo, hasHi
		}
	}
	return p.dstName, p.dstOffset, true, 0, 0, false, false
}

func (z *tzifZone) lookup(sec int64) (name string, offset ExactOffsetSec, isDST bool) {
	sec = max(-maxSeconds, min(maxSeconds, sec))
	n := len(z.transitions)
	if n == 0 {
		if z.extend != nil {
			name, offset, isDST, _, _, _, _ = z.extend.lookup(sec)
			return name, offset, isDST
		}
		t := z.types[0]
		return t.name, t.offset, t.isDST
	}
	if sec < z.transitions[0].when {
		t := z.types[0]
		return t.name, t.offset, t.isDST
	}
	if z.extend != nil && sec >= z.transitions[n-1].when {
		name, offset, isDST, _, _, _, _ = z.extend.lookup(sec)
		return name, offset, isDST
	}
	// Binary search for the largest index i with transitions[i].when <= sec.
	i, found := slices.BinarySearchFunc(z.transitions, sec, func(tr tzifTransition, target int64) int {
		if tr.when < target {
			return -1
		}
		if tr.when > target {
			return 1
		}
		return 0
	})
	if !found {
		i--
	}
	t := z.types[z.transitions[i].index]
	return t.name, t.offset, t.isDST
}

func (z *tzifZone) Offset(t float64) (float64, string) {
	sec := math.Floor(t / msPerSecond)
	sec = math.Max(-maxSeconds, math.Min(maxSeconds, sec))
	s, _ := numconv.TruncInt64(sec)
	name, off, _ := z.lookup(s)
	return off.Milliseconds(), name
}

func (z *tzifZone) OffsetSeconds(sec int64) ExactOffsetSec {
	_, off, _ := z.lookup(sec)
	return off
}

func (z *tzifZone) IsDST(sec int64) bool {
	_, _, dst := z.lookup(sec)
	return dst
}

func (z *tzifZone) Transition(sec int64, next bool) (int64, bool) {
	if next {
		if sec >= maxSeconds {
			return 0, false
		}
		sec = max(-maxSeconds, sec)
		return z.nextTransition(sec)
	}
	if sec <= -maxSeconds {
		return 0, false
	}
	sec = min(maxSeconds+1, sec)
	return z.prevTransition(sec)
}

func (z *tzifZone) nextTransition(sec int64) (int64, bool) {
	off := z.OffsetSeconds(sec)
	n := len(z.transitions)
	if n > 0 && sec < z.transitions[n-1].when {
		// Find first transition strictly after sec.
		i, found := slices.BinarySearchFunc(z.transitions, sec, func(tr tzifTransition, target int64) int {
			if tr.when < target {
				return -1
			}
			if tr.when > target {
				return 1
			}
			return 0
		})
		if found {
			i++
		}
		for ; i < n; i++ {
			when := z.transitions[i].when
			if when > maxSeconds {
				return 0, false
			}
			if z.OffsetSeconds(when) != off {
				return when, true
			}
		}
		// All remaining explicit transitions had the same offset; continue into POSIX footer.
		sec = z.transitions[n-1].when
	}
	if z.extend == nil || !z.extend.hasDST || z.extend.stdOffset == z.extend.dstOffset {
		return 0, false
	}
	_, _, _, _, hi, _, hasHi := z.extend.lookup(sec)
	if !hasHi || hi <= sec || hi > maxSeconds {
		return 0, false
	}
	return hi, true
}

func (z *tzifZone) prevTransition(sec int64) (int64, bool) {
	n := len(z.transitions)
	// Search the POSIX region first when sec is past the last explicit transition.
	if z.extend != nil && (n == 0 || sec > z.transitions[n-1].when) {
		if z.extend.hasDST && z.extend.stdOffset != z.extend.dstOffset {
			_, _, _, lo, _, hasLo, _ := z.extend.lookup(sec - 1)
			if hasLo && lo < sec && lo > -maxSeconds {
				if n == 0 || lo > z.transitions[n-1].when {
					return lo, true
				}
			}
		}
		if n == 0 {
			return 0, false
		}
		lastWhen := z.transitions[n-1].when
		if lastWhen < sec && lastWhen > -maxSeconds {
			if z.OffsetSeconds(lastWhen) != z.OffsetSeconds(lastWhen-1) {
				return lastWhen, true
			}
		}
		sec = lastWhen
	}

	if n == 0 {
		return 0, false
	}
	// Find largest index i with transitions[i].when < sec.
	i, _ := slices.BinarySearchFunc(z.transitions, sec, func(tr tzifTransition, target int64) int {
		if tr.when < target {
			return -1
		}
		if tr.when > target {
			return 1
		}
		return 0
	})
	for i--; i >= 0; i-- {
		when := z.transitions[i].when
		if when <= -maxSeconds {
			return 0, false
		}
		var prevOff ExactOffsetSec
		if i > 0 {
			prevOff = z.types[z.transitions[i-1].index].offset
		} else {
			prevOff = z.types[0].offset
		}
		curOff := z.types[z.transitions[i].index].offset
		if i == n-1 && z.extend != nil {
			curOff = z.OffsetSeconds(when)
		}
		if curOff != prevOff {
			return when, true
		}
	}
	return 0, false
}

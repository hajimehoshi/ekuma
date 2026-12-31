// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package date

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/poll"
)

// The calendar fields whose differences select interval patterns, from the largest.
const (
	calEra = iota
	calYear
	calMonth
	calDate
	calAmPm
	calHour
	calMinute
	calSecond
	calMillisecond
	calCount
)

// calendarLetters are the pattern letters of the calendar fields.
var calendarLetters = [calCount]byte{'G', 'y', 'M', 'd', 'a', 'h', 'm', 's', 'S'}

// calendarFieldOfLetter returns the calendar field of the letter of an interval format, or -1.
func calendarFieldOfLetter(c byte) int {
	m := metaOf(c)
	if !m.intervalKey {
		return -1
	}
	return int(m.calField)
}

// intervalPattern is the pattern of a range whose largest different field is a calendar
// field.
type intervalPattern struct {
	// first and second are the parts of the pattern that format the start and the end. An
	// empty first means a fallback to the full pattern second.
	first, second pattern
}

func (p intervalPattern) isEmpty() bool {
	return len(p.first) == 0 && len(p.second) == 0
}

// intervalInfo is the interval formats of a locale.
type intervalInfo struct {
	// formats maps skeletons to their interval patterns by calendar field.
	formats map[string]*[calCount]pattern
	// skeletons are the skeletons of formats, sorted.
	skeletons []string
	fallback  string
}

func newIntervalInfo(d *localeData) *intervalInfo {
	info := &intervalInfo{
		formats: map[string]*[calCount]pattern{},
	}
	fields := d.calendarFields("I")
	//ekuma:bounded-stdlib d.chain[0] is a CLDR data locale ID
	lang, _, _ := strings.Cut(string(d.chain[0]), "-")
	//ekuma:bounded-loop loads fixed CLDR interval formats for a locale/calendar (cached)
	for _, k := range sortedKeys(fields) {
		//ekuma:bounded-stdlib k is a CLDR interval format key
		raw := fields[k]
		if lang == "en" {
			// English date ranges use ordinary spaces around the en dash for web compatibility.
			//ekuma:bounded-stdlib operates on short CLDR interval pattern
			raw = strings.ReplaceAll(raw, "\u2009–\u2009", " – ")
		}
		if k == "" {
			info.fallback = raw
			continue
		}
		//ekuma:bounded-stdlib k is a CLDR interval format key
		skel, letter, ok := strings.Cut(k, "/")
		if !ok || len(letter) != 1 {
			continue
		}
		f := calendarFieldOfLetter(letter[0])
		if f < 0 {
			continue
		}
		//ekuma:bounded-stdlib skel is a CLDR date skeleton
		ps, ok := info.formats[skel]
		if !ok {
			ps = &[calCount]pattern{}
			//ekuma:bounded-stdlib skel is a CLDR date skeleton
			info.formats[skel] = ps
			info.skeletons = append(info.skeletons, skel)
		}
		if len(ps[f]) == 0 {
			ps[f] = parsePattern(raw)
		}
	}
	if info.fallback == "" {
		info.fallback = "{0} – {1}"
	}
	return info
}

// pattern returns the interval pattern of the skeleton for the calendar field.
func (info *intervalInfo) pattern(skel string, field int) pattern {
	//ekuma:bounded-stdlib skel is a CLDR date skeleton
	if ps, ok := info.formats[skel]; ok {
		return ps[field]
	}
	return nil
}

// skeletonWidths returns the number of each letter in the skeleton s.
func skeletonWidths(s string) [128]int {
	var w [128]int
	//ekuma:bounded-loop counts letters in a bounded ECMA-402/CLDR date skeleton
	for i := range len(s) {
		if s[i] < 128 {
			w[s[i]]++
		}
	}
	return w
}

// bestSkeleton returns the skeleton of the interval formats nearest to skel and the
// difference: 0 for the same skeleton, 1 for a difference in widths, 2 for a difference in
// the letters of the time zone or the hour cycle, and -1 for a difference in fields.
func (info *intervalInfo) bestSkeleton(skel string) (string, int) {
	replaced := false
	input := skel
	for _, r := range [][2]string{{"z", "v"}, {"K", "h"}, {"k", "H"}, {"b", "a"}} {
		//ekuma:bounded-stdlib operates on short CLDR skeleton
		if strings.Contains(input, r[0]) {
			//ekuma:bounded-stdlib operates on short CLDR skeleton
			input = strings.ReplaceAll(input, r[0], r[1])
			replaced = true
		}
	}
	in := skeletonWidths(input)
	bestDistance := int(^uint(0) >> 1)
	best := ""
	diff := 0
	//ekuma:bounded-loop scores fixed CLDR interval skeletons for one locale
	for _, s := range info.skeletons {
		w := skeletonWidths(s)
		distance := 0
		fieldDiff := 1
		for c := 'A'; c <= 'z'; c++ {
			a, b := in[c], w[c]
			if a == b {
				continue
			}
			switch {
			case a == 0 || b == 0:
				fieldDiff = -1
				distance += 0x1000
			case c == 'M' && (a <= 2 && b > 2 || a > 2 && b <= 2):
				distance += 0x100
			default:
				distance += abs(a - b)
			}
		}
		if distance < bestDistance {
			best = s
			bestDistance = distance
			diff = fieldDiff
		}
		if distance == 0 {
			diff = 0
			break
		}
	}
	if best == "" {
		return "", -1
	}
	if replaced && diff != -1 {
		diff = 2
	}
	return best, diff
}

// rangeFormat formats ranges of dates as ICU's DateIntervalFormat does.
type rangeFormat struct {
	gen  *generator
	info *intervalInfo
	// full is the pattern for an entire endpoint.
	full     pattern
	patterns [calCount]intervalPattern
	// datePattern and timePattern are the patterns of the date and time parts for a fallback
	// that formats the date once, or empty.
	datePattern pattern
	timePattern pattern
	// dateTime combines a date and a time.
	dateTime string
}

// normalizeHours replaces the hour field of the skeleton s by a single hour letter of the
// locale, with a day period for a 12-hour cycle.
func (r *rangeFormat) normalizeHours(s string) string {
	var hourChar, periodChar byte
	hourStart, hourLen, periodStart, periodLen := 0, 0, 0, 0
scan:
	//ekuma:bounded-loop scans a bounded ECMA-402/CLDR date skeleton
	for i := range len(s) {
		c := s[i]
		switch metaOf(c).calField {
		case calHour:
			if hourChar == 0 {
				hourChar = c
				hourStart = i
			}
			hourLen++
		case calAmPm:
			if periodChar == 0 {
				periodChar = c
				periodStart = i
			}
			periodLen++
		default:
			if hourChar != 0 && periodChar != 0 {
				break scan
			}
		}
	}
	if hourChar == 0 {
		return s
	}
	converted := r.gen.bestPattern(string(hourChar), matchOptions{})
	h := byte('H')
	switch {
	case converted.hasField('h'):
		h = 'h'
	case converted.hasField('K'):
		h = 'K'
	case converted.hasField('k'):
		h = 'k'
	}
	switch {
	case converted.hasField('B'):
		periodChar = 'B'
	case converted.hasField('b'):
		periodChar = 'b'
	case periodChar == 0:
		periodChar = 'a'
	}
	repl := string(h)
	if h != 'H' && h != 'k' {
		n := 1
		switch {
		case periodLen >= 5 || hourLen >= 5:
			n = 5
		case periodLen >= 3 || hourLen >= 3:
			n = 3
		}
		//ekuma:bounded-stdlib operates on short CLDR skeleton
		repl += strings.Repeat(string(periodChar), n)
	}
	//ekuma:bounded-alloc bounded ECMA-402/CLDR date-time skeleton
	out := s[:hourStart] + repl + s[hourStart+hourLen:]
	if periodLen > 0 {
		if periodStart > hourStart {
			periodStart += len(repl) - hourLen
		}
		//ekuma:bounded-alloc bounded ECMA-402/CLDR date-time skeleton
		out = out[:periodStart] + out[periodStart+periodLen:]
	}
	return out
}

// splitSkeleton splits the skeleton s into its date and time parts, each also in the
// normalized form of ICU's DateIntervalFormat.
func splitSkeleton(s string) (date, normDate, time, normTime string) {
	var d, nd, t, nt poll.StringBuilder
	var e, dd, mm, y, m, v, z int
	var hourChar byte
	//ekuma:bounded-loop splits a bounded ECMA-402/CLDR date skeleton
	for i := range len(s) {
		c := s[i]
		switch metaOf(c).splitNorm {
		case splitDateWeekday:
			d.AppendByte(poll.Bounded, c)
			e++
		case splitDateDay:
			d.AppendByte(poll.Bounded, c)
			dd++
		case splitDateMonth:
			d.AppendByte(poll.Bounded, c)
			mm++
		case splitDateYear:
			d.AppendByte(poll.Bounded, c)
			y++
		case splitDateDirect:
			nd.AppendByte(poll.Bounded, c)
			d.AppendByte(poll.Bounded, c)
		case splitTimeHour:
			t.AppendByte(poll.Bounded, c)
			if hourChar == 0 {
				hourChar = c
			}
		case splitTimeMinute:
			t.AppendByte(poll.Bounded, c)
			m++
		case splitZoneShort:
			z++
			t.AppendByte(poll.Bounded, c)
		case splitZoneGeneric:
			v++
			t.AppendByte(poll.Bounded, c)
		case splitTimeDayPeriod:
			// The day period goes with the hour.
			t.AppendByte(poll.Bounded, c)
		case splitTimeDirect, splitZoneDirect:
			t.AppendByte(poll.Bounded, c)
			nt.AppendByte(poll.Bounded, c)
		}
	}
	//ekuma:bounded-stdlib operates on short CLDR skeleton
	nd.WriteString(poll.Bounded, strings.Repeat("y", y))
	switch {
	case mm == 0:
	case mm < 3:
		nd.AppendByte(poll.Bounded, 'M')
	default:
		//ekuma:bounded-stdlib operates on short CLDR skeleton
		nd.WriteString(poll.Bounded, strings.Repeat("M", min(mm, 5)))
	}
	switch {
	case e == 0:
	case e <= 3:
		nd.AppendByte(poll.Bounded, 'E')
	default:
		//ekuma:bounded-stdlib operates on short CLDR skeleton
		nd.WriteString(poll.Bounded, strings.Repeat("E", min(e, 6)))
	}
	if dd > 0 {
		nd.AppendByte(poll.Bounded, 'd')
	}
	if hourChar != 0 {
		nt.AppendByte(poll.Bounded, hourChar)
	}
	if m > 0 {
		nt.AppendByte(poll.Bounded, 'm')
	}
	if z > 0 {
		nt.AppendByte(poll.Bounded, 'z')
	}
	if v > 0 {
		nt.AppendByte(poll.Bounded, 'v')
	}
	return d.String(), nd.String(), t.String(), nt.String()
}

// intervalField maps pattern letters that represent the same calendar field in interval
// patterns (such as stand-alone and format variants) to a canonical letter.
func intervalField(c byte) byte {
	if canon := metaOf(c).canonicalIntervalLetter; canon != 0 {
		return canon
	}
	return c
}

// splitInterval splits the interval pattern p at the first field whose semantic calendar
// field repeats.
func splitInterval(p pattern) intervalPattern {
	var seen [128]bool
	//ekuma:bounded-loop splits a fixed CLDR interval pattern
	for i, it := range p {
		if it.ch == 0 {
			continue
		}
		f := intervalField(it.ch)
		if seen[f] {
			return intervalPattern{
				first:  p[:i],
				second: p[i:],
			}
		}
		seen[f] = true
	}
	return intervalPattern{
		first: p,
	}
}

// adjustWidths lengthens the fields of the interval pattern p, found for the skeleton best, to
// those of the skeleton input.
func adjustWidths(input, best string, p pattern, diff int) pattern {
	in := skeletonWidths(input)
	bw := skeletonWidths(best)
	out := p.clone()
	if diff == 2 {
		out = replaceUnquotedFields(out, input)
	}
	if out.hasField('a') && bw['a'] == 0 {
		bw['a'] = 1
	}
	if out.hasField('b') && bw['b'] == 0 {
		bw['b'] = 1
	}
	//ekuma:bounded-loop adjusts field widths of a fixed CLDR interval pattern
	for i, it := range out {
		if it.ch == 0 {
			continue
		}
		sc := it.ch
		if bw[sc] == 0 && in[sc] == 0 {
			if eq := metaOf(sc).widthEquiv; eq != 0 {
				sc = eq
			}
		}
		if n, w := bw[sc], in[sc]; n == it.n && w > n {
			out[i].n = w
		}
	}
	return out
}

// replaceUnquotedFields replaces field letters in p when diff == 2 and input requests the
// corresponding replacement letter.
func replaceUnquotedFields(p pattern, input string) pattern {
	var repl [128]byte
	hasRepl := false
	for _, r := range [][2]byte{{'z', 'v'}, {'K', 'h'}, {'k', 'H'}, {'b', 'a'}} {
		//ekuma:bounded-stdlib operates on short CLDR pattern
		if strings.IndexByte(input, r[0]) >= 0 {
			repl[r[1]] = r[0]
			hasRepl = true
		}
	}
	if !hasRepl {
		return p
	}
	//ekuma:bounded-loop checks 4 fixed letter replacements and updates a fixed CLDR interval pattern
	for i, it := range p {
		if it.ch != 0 && repl[it.ch] != 0 {
			p[i].ch = repl[it.ch]
		}
	}
	return p
}

// fieldInSkeleton reports whether the skeleton s has the option of the calendar field, which is
// calEra, calYear, calMonth or calDate. A weekday is not a day.
func fieldInSkeleton(field int, s string) bool {
	//ekuma:bounded-loop scans a bounded ECMA-402/CLDR date skeleton
	for i := range len(s) {
		m := metaOf(s[i])
		if int(m.calField) != field {
			continue
		}
		switch m.resolvedOptionKey {
		case optEra, optYear, optYearNumeric, optMonth, optDay:
			return true
		}
	}
	return false
}

// hasTimeField reports whether the time part of a split skeleton contains an actual time field
// (as opposed to only time zone fields).
func hasTimeField(s string) bool {
	//ekuma:bounded-loop scans a bounded ECMA-402/CLDR date skeleton
	for i := range len(s) {
		if metaOf(s[i]).skeletonGroup == groupTime {
			return true
		}
	}
	return false
}

// newRangeFormat returns the range format for the requested skeleton.
func newRangeFormat(g *generator, skeleton string, monthDayOnly bool) *rangeFormat {
	r := &rangeFormat{
		gen:  g,
		info: g.intervalInfo(),
	}
	r.full = g.bestPattern(skeleton, matchOptions{})
	skel := r.normalizeHours(skeleton)
	date, normDate, time, normTime := splitSkeleton(skel)
	hasTime := hasTimeField(time)
	if hasTime && date != "" {
		r.dateTime, _ = g.data.calendar("Cm")
	}
	r.setSeparate(normDate, normTime, date, time, hasTime, monthDayOnly)
	switch {
	case time != "" && date == "":
		//ekuma:bounded-alloc bounded ECMA-402/CLDR time skeleton
		full := g.bestPattern("yMd"+time, matchOptions{})
		for _, f := range []int{calDate, calMonth, calYear} {
			r.patterns[f] = intervalPattern{
				second: full,
			}
		}
		r.patterns[calEra] = intervalPattern{
			//ekuma:bounded-alloc bounded ECMA-402/CLDR time skeleton
			second: g.bestPattern("GyMd"+time, matchOptions{}),
		}
	case time != "" && date != "":
		s := skeleton
		for _, f := range []struct {
			field  int
			letter string
		}{{calDate, "d"}, {calMonth, "M"}, {calYear, "y"}, {calEra, "G"}} {
			if monthDayOnly && (f.field == calYear || f.field == calEra) {
				continue
			}
			if isFieldIgnored(r.full, f.field) {
				continue
			}
			if !fieldInSkeleton(f.field, date) {
				//ekuma:bounded-alloc prepends 1-byte field letter to bounded date-time skeleton
				s = f.letter + s
				r.patterns[f.field] = intervalPattern{
					second: g.bestPattern(s, matchOptions{}),
				}
			}
		}
		if hasTime {
			datePattern := g.bestPattern(date, matchOptions{})
			for _, f := range []int{calAmPm, calHour, calMinute} {
				ip := r.patterns[f]
				if len(ip.first) == 0 {
					continue
				}
				r.patterns[f] = splitInterval(substituteMessage(r.dateTime, appendItems(ip.first.clone(), ip.second), datePattern))
			}
		}
	}
	return r
}

func (r *rangeFormat) setSeparate(normDate, normTime, date, time string, hasTime, monthDayOnly bool) {
	skel := normDate
	if normTime != "" {
		skel = normTime
	}
	best, diff := r.info.bestSkeleton(skel)
	if best == "" {
		return
	}
	if date != "" {
		r.datePattern = r.gen.bestPattern(date, matchOptions{})
	}
	if hasTime {
		r.timePattern = r.gen.bestPattern(time, matchOptions{})
	}
	if diff == -1 {
		return
	}
	if normTime == "" {
		r.setInterval(calDate, skel, best, diff, false)
		if ext, extBest, ok := r.setInterval(calMonth, skel, best, diff, true); ok {
			skel, best = ext, extBest
		}
		if monthDayOnly {
			return
		}
		if ext, extBest, ok := r.setInterval(calYear, skel, best, diff, true); ok {
			skel, best = ext, extBest
		}
		r.setInterval(calEra, skel, best, diff, true)
	} else {
		r.setInterval(calMinute, skel, best, diff, false)
		r.setInterval(calHour, skel, best, diff, false)
		r.setInterval(calAmPm, skel, best, diff, false)
	}
}

// isFieldIgnored reports whether the pattern p has no field smaller than or equal to the
// calendar field.
func isFieldIgnored(p pattern, field int) bool {
	//ekuma:bounded-loop scans items of a fixed CLDR date pattern
	for _, it := range p {
		if it.ch == 0 {
			continue
		}
		f := calendarFieldOfPattern(it.ch)
		if f >= 0 && f >= field {
			return false
		}
	}
	return true
}

// calendarFieldOfPattern returns the calendar field of the pattern letter c, or -1.
func calendarFieldOfPattern(c byte) int {
	return int(metaOf(c).calField)
}

// setInterval sets the interval pattern of the calendar field from the interval formats of
// best, adjusted to skel. When extend is true and best has no pattern for the field, it looks
// for one with the letter of the field added, and returns the extended skeletons.
func (r *rangeFormat) setInterval(field int, skel, best string, diff int, extend bool) (string, string, bool) {
	p := r.info.pattern(best, field)
	var extSkel, extBest string
	if len(p) == 0 {
		if isFieldIgnored(parsePattern(best), field) {
			return "", "", false
		}
		if field == calAmPm {
			if p = r.info.pattern(best, calHour); len(p) > 0 {
				r.patterns[field] = splitInterval(adjustWidths(skel, best, p, diff))
			}
			return "", "", false
		}
		if extend {
			letter := string(calendarLetters[field])
			//ekuma:bounded-alloc prepends 1-byte field letter to bounded date-time skeleton
			extSkel = letter + skel
			//ekuma:bounded-alloc prepends 1-byte field letter to bounded date-time skeleton
			extBest = letter + best
			if p = r.info.pattern(extBest, field); len(p) > 0 {
				best = extBest
			} else if diff == 0 {
				if b, d := r.info.bestSkeleton(extBest); b != "" && d != -1 {
					p = r.info.pattern(b, field)
					best = b
				}
			}
		}
	}
	if len(p) > 0 {
		r.patterns[field] = splitInterval(adjustWidths(skel, best, p, diff))
	}
	if extend && extSkel != "" {
		return extSkel, extBest, true
	}
	return "", "", false
}

// RangePart is a part of a formatted range of dates.
type RangePart struct {
	Type   string
	Value  string
	Source string
}

// largestDifference returns the largest calendar field in which a and b differ, or calCount.
func largestDifference(a, b localTime) int {
	switch {
	//ekuma:bounded-stdlib era names are canonical short calendar era IDs
	case a.era != b.era || a.gregorianEra != b.gregorianEra:
		return calEra
	case a.year != b.year:
		return calYear
	case a.month != b.month || a.leapMonth != b.leapMonth:
		return calMonth
	case a.day != b.day:
		return calDate
	case (a.hour < 12) != (b.hour < 12):
		return calAmPm
	case a.hour != b.hour:
		return calHour
	case a.minute != b.minute:
		return calMinute
	case a.second != b.second:
		return calSecond
	case a.millisecond != b.millisecond:
		return calMillisecond
	}
	return calCount
}

// fieldPart is a part of a formatted range with the letter of its field.
type fieldPart struct {
	Part
	letter byte
}

// fractionalSecondDiffers reports whether p contains a sub-second field whose formatted
// value differs between a and b.
func fractionalSecondDiffers(p pattern, a, b localTime) bool {
	var width int
	//ekuma:bounded-loop scans items of a fixed CLDR date pattern
	for _, it := range p {
		switch it.ch {
		case 'A':
			return a.millisecond != b.millisecond
		case 'S':
			if it.n > width {
				width = it.n
			}
		}
	}
	switch {
	case width >= 3:
		return a.millisecond != b.millisecond
	case width == 2:
		return a.millisecond/10 != b.millisecond/10
	case width == 1:
		return a.millisecond/100 != b.millisecond/100
	default:
		return false
	}
}

// flexibleDayPeriodDiffers reports whether p contains a flexible day period field whose
// formatted value differs between a and b.
func (fm *Formatter) flexibleDayPeriodDiffers(p pattern, a, b localTime) bool {
	var n int
	hasMinute, hasSecond := false, false
	//ekuma:bounded-loop scans items of a fixed CLDR date pattern
	for _, it := range p {
		switch it.ch {
		case 'B':
			n = it.n
		case 'm':
			hasMinute = true
		case 's':
			hasSecond = true
		}
	}
	if n == 0 {
		return false
	}
	//ekuma:bounded-stdlib flexible day period names are short CLDR identifiers
	return fm.flexibleDayPeriod(a, n, hasMinute, hasSecond) != fm.flexibleDayPeriod(b, n, hasMinute, hasSecond)
}

// timeZoneDiffers reports whether p contains a time zone field whose formatted value differs
// between zx and zy.
func (fm *Formatter) timeZoneDiffers(p pattern, zx, zy zoneAt) bool {
	if zx.t == zy.t {
		return false
	}
	//ekuma:bounded-loop scans items of a fixed CLDR date pattern
	for _, it := range p {
		if metaOf(it.ch).skeletonGroup != groupZone {
			continue
		}
		if it.ch == 'Z' {
			if zx.offset != zy.offset {
				return true
			}
			continue
		}
		//ekuma:bounded-stdlib formatted time zone names are short CLDR/GMT labels
		if fm.zones.format(it.ch, it.n, zx) != fm.zones.format(it.ch, it.n, zy) {
			return true
		}
	}
	return false
}

// fallbackReversed reports whether the fallback message pattern places {1} before {0}.
func fallbackReversed(p string) bool {
	seen1 := false
	//ekuma:bounded-loop scans fixed CLDR interval fallback message pattern
	for i := 0; i+2 < len(p); i++ {
		if p[i] != '{' || p[i+2] != '}' {
			continue
		}
		switch p[i+1] {
		case '0':
			return seen1
		case '1':
			seen1 = true
		}
	}
	return false
}

// FormatRange returns the parts of the range of dates from x to y, in milliseconds since the
// epoch.
func (fm *Formatter) FormatRange(x, y int64, plain bool) []RangePart {
	r := fm.rangeFormat()
	zx := fm.zoneAt(x, plain)
	zy := fm.zoneAt(y, plain)
	ax := fm.localTime(x + zx.offset)
	ay := fm.localTime(y + zy.offset)
	field := largestDifference(ax, ay)
	if field == calMillisecond && !fractionalSecondDiffers(r.full, ax, ay) {
		field = calCount
	}
	if field > calAmPm && fm.flexibleDayPeriodDiffers(r.full, ax, ay) {
		field = calAmPm
	}
	shared := func() []RangePart {
		var out []RangePart
		//ekuma:bounded-loop wraps parts of a fixed CLDR date-time pattern with shared source
		for _, p := range fm.Format(x, plain) {
			out = append(out, RangePart{
				Type:   p.Type,
				Value:  p.Value,
				Source: "shared",
			})
		}
		return out
	}
	var parts []fieldPart
	reversed := false
	if field == calCount {
		if !fm.timeZoneDiffers(r.full, zx, zy) {
			return shared()
		}
		parts = fm.fallback(r, r.full, x, y, plain, true)
		reversed = fallbackReversed(r.info.fallback)
	} else {
		ip := r.patterns[field]
		switch {
		case ip.isEmpty():
			if isFieldIgnored(r.full, field) && !fm.timeZoneDiffers(r.full, zx, zy) {
				return shared()
			}
			parts = fm.fallback(r, r.full, x, y, plain, field >= calAmPm)
			reversed = fallbackReversed(r.info.fallback)
		case len(ip.first) == 0:
			parts = fm.fallback(r, ip.second, x, y, plain, field >= calAmPm)
			reversed = fallbackReversed(r.info.fallback)
		default:
			parts = fm.fieldParts(ip.first, x, plain)
			parts = poll.AppendSlice(poll.Bounded, parts, fm.fieldParts(ip.second, y, plain)...)
		}
	}
	return withSources(mergeLiterals(parts), reversed)
}

// rangeFormat returns the range format of the formatter.
func (fm *Formatter) rangeFormat() *rangeFormat {
	if fm.ranges == nil {
		t := fm.f.tag
		if hc := fm.f.hourCycle; hc != "" {
			t = t.WithKeyword("hc", hc)
		}
		if fm.numberingSystem != "" {
			t = t.WithKeyword("nu", fm.numberingSystem)
		}
		fm.ranges = newRangeFormat(generatorFor(t, fm.f.calendar), newSkeletonItems(fm.f.items).String(), fm.f.monthDayOnly)
	}
	return fm.ranges
}

// fallback returns the parts of the range from x to y with the fallback pattern, formatting
// the date once when both are on the same day.
func (fm *Formatter) fallback(r *rangeFormat, full pattern, x, y int64, plain, sameDay bool) []fieldPart {
	formatRange := func(p pattern) []fieldPart {
		//ekuma:bounded-alloc CLDR date interval fallback pattern has bounded field parts
		out := make([]fieldPart, 0, 2*len(p)+1)
		//ekuma:bounded-loop substitutes {0}/{1} in fixed CLDR interval fallback/dateTime pattern
		for _, s := range splitMessage(r.info.fallback) {
			switch s {
			case "{0}":
				out = poll.AppendSlice(poll.Bounded, out, fm.fieldParts(p, x, plain)...)
			case "{1}":
				out = poll.AppendSlice(poll.Bounded, out, fm.fieldParts(p, y, plain)...)
			default:
				out = append(out, fieldPart{Type: "literal", Value: s})
			}
		}
		return out
	}
	if sameDay && len(r.datePattern) > 0 && len(r.timePattern) > 0 {
		var out []fieldPart
		//ekuma:bounded-loop substitutes {0}/{1} in fixed CLDR interval fallback/dateTime pattern
		for _, s := range splitMessage(r.dateTime) {
			switch s {
			case "{0}":
				out = poll.AppendSlice(poll.Bounded, out, formatRange(r.timePattern)...)
			case "{1}":
				out = poll.AppendSlice(poll.Bounded, out, fm.fieldParts(r.datePattern, x, plain)...)
			default:
				//ekuma:bounded-loop substitutes {0}/{1} in fixed CLDR interval fallback/dateTime pattern
				for _, it := range parsePattern(s) {
					out = append(out, fieldPart{Type: "literal", Value: it.lit})
				}
			}
		}
		return out
	}
	return formatRange(full)
}

// splitMessage splits the message pattern p into its arguments and the texts between them.
func splitMessage(p string) []string {
	var out []string
	//ekuma:bounded-loop splits fixed CLDR date-time message pattern on {0}/{1}
	for len(p) > 0 {
		//ekuma:bounded-stdlib operates on short CLDR message pattern
		i := strings.IndexByte(p, '{')
		if i < 0 || i+2 >= len(p) || p[i+2] != '}' {
			out = append(out, p)
			break
		}
		if i > 0 {
			out = append(out, p[:i])
		}
		out = append(out, p[i:i+3])
		p = p[i+3:]
	}
	return out
}

// fieldParts returns the parts of t formatted with the pattern p, with their letters.
func (fm *Formatter) fieldParts(p pattern, t int64, plain bool) []fieldPart {
	return fm.formatFieldParts(p, t, plain, fm.f.patternNumbers(p))
}

// mergeLiterals merges adjacent literal parts.
func mergeLiterals(parts []fieldPart) []fieldPart {
	out := parts[:0]
	//ekuma:bounded-loop merges adjacent literal parts of a formatted date range
	for _, p := range parts {
		if p.Value == "" && p.Type == "literal" {
			continue
		}
		if n := len(out); n > 0 && p.Type == "literal" && out[n-1].Type == "literal" {
			out[n-1].Value += p.Value
			continue
		}
		out = append(out, p)
	}
	return out
}

// withSources returns parts with the sources of ICU's spans: the fields that appear twice,
// and what is between them, come from the start and the end. When reversed is true, the first
// span comes from the end and the second from the start.
func withSources(parts []fieldPart, reversed bool) []RangePart {
	s1a, s1b, s2a, s2b := len(parts), -1, len(parts), -1
	//ekuma:bounded-loop assigns startRange/endRange/shared sources over bounded date range parts
	for i, p := range parts {
		if p.letter == 0 {
			continue
		}
		pf := intervalField(p.letter)
		//ekuma:bounded-loop assigns startRange/endRange/shared sources over bounded date range parts
		for j := i + 1; j < len(parts); j++ {
			if intervalField(parts[j].letter) != pf {
				continue
			}
			s1a = min(s1a, i)
			s1b = max(s1b, i)
			s2a = min(s2a, j)
			s2b = max(s2b, j)
			break
		}
	}
	firstSource, secondSource := "startRange", "endRange"
	if reversed {
		firstSource, secondSource = "endRange", "startRange"
	}
	//ekuma:bounded-alloc CLDR date interval has bounded range parts
	out := make([]RangePart, len(parts))
	//ekuma:bounded-loop assigns startRange/endRange/shared sources over bounded date range parts
	for i, p := range parts {
		src := "shared"
		switch {
		case s1a <= i && i <= s1b:
			src = firstSource
		case s2a <= i && i <= s2b:
			src = secondSource
		}
		out[i] = RangePart{
			Type:   p.Type,
			Value:  webCompatible(p.Value),
			Source: src,
		}
	}
	return out
}

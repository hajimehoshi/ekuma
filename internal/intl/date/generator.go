// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package date

import (
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/cache"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
)

// genPattern is a pattern of a generator with its skeleton.
type genPattern struct {
	skel    *skeleton
	base    string
	pattern pattern
	// specified is the skeleton that the pattern was given with, or nil when the skeleton
	// is that of the pattern.
	specified *skeleton
}

// generator chooses the patterns for skeletons as ICU's DateTimePatternGenerator does.
type generator struct {
	data *localeData
	// patterns are in the order of the search for the best pattern.
	patterns []*genPattern
	// defaultHour is the hour letter of the locale.
	defaultHour byte
	// allowedHours are the hour formats that the locale allows, most preferred first.
	allowedHours []string
	// dateTime are the patterns that combine a date and a time, by style from full to short.
	dateTime [4]string
	// appendItems are the patterns that append a field to a pattern, by field.
	appendItems [fieldCount]string
	// fieldNames are the display names of the fields, by field.
	fieldNames [fieldCount]string
	// decimal is the decimal separator.
	decimal string
	// intervals is the lazily loaded interval formats of the locale and calendar.
	intervalsOnce sync.Once
	intervals     *intervalInfo
}

func (g *generator) intervalInfo() *intervalInfo {
	g.intervalsOnce.Do(func() {
		g.intervals = newIntervalInfo(g.data)
	})
	return g.intervals
}

// generatorKey is the key of the cache of generators.
type generatorKey struct {
	base     string
	region   string
	nu       string
	hc       string
	calendar string
}

func makeGeneratorKey(t locale.Tag, cal string) generatorKey {
	nu, _ := t.Keyword("nu")
	hc, _ := t.Keyword("hc")
	switch hc {
	case "h11", "h12", "h23", "h24":
	default:
		hc = ""
	}
	return generatorKey{
		base:     t.BaseName(poll.Bounded),
		region:   t.EffectiveRegion(),
		nu:       nu,
		hc:       hc,
		calendar: cal,
	}
}

const maxGeneratorCache = 128

var generators = cache.TwoGen[generatorKey, *generator]{
	Max: maxGeneratorCache,
}

// generatorFor returns the generator of the available locale tag t for the calendar cal.
func generatorFor(t locale.Tag, cal string) *generator {
	// Construction depends only on t's base name, effective region, and "hc" and "nu" keywords.
	k := makeGeneratorKey(t, cal)
	if g, ok := generators.Get(k); ok {
		return g
	}
	//ekuma:bounded-stdlib clones bounded CLDR generator cache keys on miss
	k.base = strings.Clone(k.base)
	//ekuma:bounded-stdlib clones bounded CLDR generator cache keys on miss
	k.region = strings.Clone(k.region)
	//ekuma:bounded-stdlib clones bounded CLDR generator cache keys on miss
	k.nu = strings.Clone(k.nu)
	//ekuma:bounded-stdlib clones bounded CLDR generator cache keys on miss
	k.hc = strings.Clone(k.hc)
	//ekuma:bounded-stdlib clones bounded CLDR generator cache keys on miss
	k.calendar = strings.Clone(k.calendar)
	return generators.Store(k, newGenerator(t, cal))
}

// canonicalItems are the patterns of single fields that every generator has.
var canonicalItems = []string{"G", "y", "Q", "M", "w", "W", "E", "D", "F", "d", "a", "H", "m", "s", "S", "v"}

// appendItemNames and fieldNameKeys are the CLDR names of the fields for their append items
// and display names.
var (
	appendItemNames = [fieldCount]string{"Era", "Year", "Quarter", "Month", "Week", "", "Day-Of-Week", "", "", "Day", "", "Hour", "Minute", "Second", "", "Timezone"}
	fieldNameKeys   = [fieldCount]string{"era", "year", "quarter", "month", "week", "weekOfMonth", "weekday", "dayOfYear", "weekdayOfMonth", "day", "dayperiod", "hour", "minute", "second", "", "zone"}
)

// styleLetters are the letters of the records for the styles from full to short.
var styleLetters = [4]string{"f", "l", "m", "s"}

func newGenerator(t locale.Tag, cal string) *generator {
	cldrLocale := locale.DataLocale(t.BaseName(poll.Bounded))
	d := localeDataFor(cldrLocale, cal)
	g := &generator{
		data: d,
	}
	for _, p := range canonicalItems {
		g.add(p, "", false)
	}
	for _, s := range styleLetters {
		//ekuma:bounded-alloc 2-byte CLDR date-format style key
		if p, ok := d.calendar("F" + s); ok {
			g.add(p, "", false)
		}
		//ekuma:bounded-alloc 2-byte CLDR time-format style key
		if p, ok := d.calendar("T" + s); ok {
			g.add(p, "", false)
		}
	}
	formats := d.calendarFields("S")
	//ekuma:bounded-loop loads fixed CLDR available formats for a locale/calendar (cached)
	for _, k := range sortedKeys(formats) {
		//ekuma:bounded-stdlib k is a CLDR date skeleton key
		g.add(formats[k], k, true)
	}
	// The patterns are searched by the first letter of their base, upper case first, and
	// then in the order they were added.
	//ekuma:bounded-stdlib sorts fixed CLDR available formats table
	slices.SortStableFunc(g.patterns, func(a, b *genPattern) int {
		return int(a.base[0]) - int(b.base[0])
	})

	for i, s := range styleLetters {
		//ekuma:bounded-alloc 2-byte CLDR dateTime format style key
		p, ok := d.calendar("A" + s)
		if !ok {
			//ekuma:bounded-alloc 2-byte CLDR dateTime format style key
			p, _ = d.calendar("C" + s)
		}
		g.dateTime[i] = p
	}
	for f, n := range appendItemNames {
		if n == "" {
			continue
		}
		//ekuma:bounded-alloc fixed CLDR appendItem field name
		if p, ok := d.calendar("Y" + n); ok {
			g.appendItems[f] = p
		}
	}
	for f, k := range fieldNameKeys {
		if k == "" {
			continue
		}
		if n, ok := d.lookup(cldr.DateFieldNames, k); ok {
			g.fieldNames[f] = n
		}
	}
	nu := locale.NumberingSystemOf(cldrLocale)
	if v, ok := t.Keyword("nu"); ok && v != "" {
		nu = v
	}
	g.decimal = d.numberSymbol(nu, "d")

	g.allowedHours, g.defaultHour = allowedHours(t)
	switch hc, _ := t.Keyword("hc"); hc {
	case "h11":
		g.defaultHour = 'K'
	case "h12":
		g.defaultHour = 'h'
	case "h23":
		g.defaultHour = 'H'
	case "h24":
		g.defaultHour = 'k'
	}
	return g
}

// add adds the pattern p with the skeleton skel, or with its own skeleton when skel is
// empty. A pattern whose skeleton the generator already has replaces it only when override
// is true.
func (g *generator) add(p, skel string, override bool) {
	parsed := parsePattern(p)
	var s *skeleton
	if skel != "" {
		s = newSkeleton(skel)
	} else {
		s = newSkeletonItems(parsed)
	}
	base := s.base()
	if !override {
		//ekuma:bounded-loop deduplicates against fixed CLDR pattern list for one locale (cached)
		for _, e := range g.patterns {
			//ekuma:bounded-stdlib base is a CLDR date skeleton (<= 16 bytes)
			if e.base == base && (e.specified == nil || skel != "") {
				return
			}
		}
	}
	//ekuma:bounded-loop deduplicates against fixed CLDR pattern list for one locale (cached)
	for _, e := range g.patterns {
		//ekuma:bounded-stdlib base is a CLDR date skeleton (<= 16 bytes)
		if e.base == base && e.skel.types == s.types {
			if !override || (skel != "" && e.specified != nil) {
				return
			}
			e.pattern = parsed
			if skel != "" {
				e.specified = s
			} else {
				e.specified = nil
			}
			return
		}
	}
	e := &genPattern{
		skel:    s,
		base:    base,
		pattern: parsed,
	}
	if skel != "" {
		e.specified = s
	}
	g.patterns = append(g.patterns, e)
}

// bestRaw returns the pattern whose skeleton is the nearest to req in the fields of mask.
func (g *generator) bestRaw(req *skeleton, mask int, info *distanceInfo) *genPattern {
	bestDistance := int(^uint(0) >> 1)
	bestMissing := -1
	var best *genPattern
	var tmp distanceInfo
	//ekuma:bounded-loop scores fixed CLDR patterns for one locale
	for _, e := range g.patterns {
		// A two-digit year pattern can include a literal marking an abbreviated year.
		numericYears := req.types[fieldYear] > 0 && e.skel.types[fieldYear] > 0
		if numericYears && req.lens[fieldYear] != 2 && e.skel.lens[fieldYear] == 2 {
			continue
		}
		d := req.distance(e.skel, mask, &tmp)
		if d < bestDistance || d == bestDistance && bestMissing < tmp.missing {
			bestDistance = d
			bestMissing = tmp.missing
			best = e
			*info = tmp
			if d == 0 {
				break
			}
		}
	}
	return best
}

// mapHourLetters replaces the hour letters "j", "C" and "J" of the skeleton s, and reports
// whether s has "J".
func (g *generator) mapHourLetters(s string) (pattern, bool) {
	items := parsePattern(s)
	//ekuma:bounded-alloc CLDR date pattern has bounded token count
	out := make(pattern, 0, len(items))
	usesJ := false
	//ekuma:bounded-loop maps hour letters of a bounded ECMA-402/CLDR skeleton
	for _, it := range items {
		if it.ch == 0 {
			continue
		}
		switch it.ch {
		case 'j', 'C':
			extra := it.n - 1
			hourLen := 1 + extra&1
			periodLen := 1
			if extra >= 2 {
				periodLen = 3 + extra>>1
			}
			hour := byte('h')
			period := byte('a')
			if it.ch == 'j' {
				hour = g.defaultHour
			} else {
				best := g.allowedHours[0]
				switch best[0] {
				case 'H':
					hour = 'H'
				case 'K':
					hour = 'K'
				case 'k':
					hour = 'k'
				}
				switch {
				case strings.HasSuffix(best, "B"):
					period = 'B'
				case strings.HasSuffix(best, "b"):
					period = 'b'
				}
			}
			if hour == 'H' || hour == 'k' {
				periodLen = 0
			}
			if periodLen > 0 {
				out = append(out, item{ch: period, n: periodLen})
			}
			out = append(out, item{ch: hour, n: hourLen})
		case 'J':
			out = append(out, item{ch: 'H', n: it.n})
			usesJ = true
		default:
			out = append(out, it)
		}
	}
	return out, usesJ
}

// PatternForSkeleton returns the locale's pattern for an ICU skeleton, optionally matching the requested hour width.
func PatternForSkeleton(l, cal, skeleton string, matchHourWidth bool) string {
	return generatorFor(parseLocale(l), cal).bestPattern(skeleton, matchOptions{
		hourLength: matchHourWidth,
	}).String()
}

// matchOptions are the options of the adjustment of field lengths.
type matchOptions struct {
	// hourLength keeps the length of the requested hour field.
	hourLength bool
}

// bestPattern returns the pattern for the skeleton s.
func (g *generator) bestPattern(s string, opts matchOptions) pattern {
	mapped, usesJ := g.mapHourLetters(s)
	req := newSkeletonItems(mapped)
	var info distanceInfo
	best := g.bestRaw(req, -1, &info)
	if info.missing == 0 && info.extra == 0 {
		return g.adjust(best.pattern, best.specified, req, usesJ, false, opts)
	}
	needed := req.fieldMask()
	datePattern := g.bestAppending(req, needed&dateFieldMask, usesJ, opts)
	timePattern := g.bestAppending(req, needed&timeFieldMask, usesJ, opts)
	if len(datePattern) == 0 {
		return timePattern
	}
	if len(timePattern) == 0 {
		return datePattern
	}
	style := 3
	switch req.baseLens[fieldMonth] {
	case 4:
		if req.baseLens[fieldWeekday] > 0 {
			style = 0
		} else {
			style = 1
		}
	case 3:
		style = 2
	}
	return substituteMessage(g.dateTime[style], timePattern, datePattern)
}

// Masks of the seconds and fractional seconds fields.
const (
	fractionalMask           = 1 << fieldFractionalSecond
	secondAndFractionalMasks = 1<<fieldSecond | fractionalMask
)

// bestAppending returns the pattern for the fields of mask of req, appending the fields that
// no pattern has.
func (g *generator) bestAppending(req *skeleton, mask int, usesJ bool, opts matchOptions) pattern {
	if mask == 0 {
		return nil
	}
	var info distanceInfo
	e := g.bestRaw(req, mask, &info)
	result := g.adjust(e.pattern, e.specified, req, usesJ, false, opts)
	if info.missing == 0 && info.extra == 0 {
		return result
	}
	last := 0
	//ekuma:bounded-loop clears at least one bit of the 16-bit missing-fields mask per iteration
	for info.missing != 0 {
		if last == info.missing {
			break
		}
		if info.missing&secondAndFractionalMasks == fractionalMask && mask&secondAndFractionalMasks == secondAndFractionalMasks {
			result = g.adjust(result, e.specified, req, usesJ, true, opts)
			info.missing &^= fractionalMask
			continue
		}
		start := info.missing
		e = g.bestRaw(req, info.missing, &info)
		tmp := g.adjust(e.pattern, e.specified, req, usesJ, false, opts)
		found := start &^ info.missing
		top := bits.Len(uint(found)) - 1
		if top >= 0 {
			format := g.appendItems[top]
			if format == "" {
				format = "{0} ├{2}: {1}┤"
			}
			name := g.fieldNames[top]
			if name == "" {
				name = "F" + strconv.Itoa(top)
			}
			result = substituteMessage(format, result, tmp, pattern{{lit: name}})
		}
		last = info.missing
	}
	return result
}

// adjust adjusts the field letters and lengths of the pattern p, found for the request req,
// to those of req. specified is the skeleton that p was given with, or nil. fixFractional
// appends the fractional seconds of req to the seconds.
func (g *generator) adjust(p pattern, specified, req *skeleton, usesJ, fixFractional bool, opts matchOptions) pattern {
	//ekuma:bounded-alloc CLDR date pattern has bounded token count
	out := make(pattern, 0, len(p))
	//ekuma:bounded-loop adjusts items of a fixed CLDR date-time pattern
	for _, it := range p {
		if it.ch == 0 {
			out = appendItem(out, it)
			continue
		}
		ci := canonicalIndex(it.ch, it.n)
		if ci < 0 {
			out = appendItem(out, it)
			continue
		}
		row := fieldTypes[ci]
		f := row.field
		if fixFractional && f == fieldSecond {
			out = appendItem(out, it)
			out = appendItem(out, item{lit: g.decimal})
			out = appendItem(out, item{
				ch: req.chars[fieldFractionalSecond],
				n:  int(req.lens[fieldFractionalSecond]),
			})
			continue
		}
		if req.types[f] == 0 {
			out = appendItem(out, it)
			continue
		}
		reqChar := req.chars[f]
		reqLen := int(req.lens[f])
		if reqChar == 'E' && reqLen < 3 {
			reqLen = 3
		}
		adjLen := reqLen
		switch {
		case f == fieldHour && !opts.hourLength, f == fieldMinute, f == fieldSecond:
			adjLen = it.n
		case specified != nil && reqChar != 'c' && reqChar != 'e':
			skelLen := int(specified.lens[f])
			patNumeric := row.typ > 0
			reqNumeric := req.types[f] > 0
			if skelLen == reqLen || patNumeric != reqNumeric {
				adjLen = it.n
			}
		}
		c := reqChar
		if f == fieldHour || f == fieldMonth || f == fieldWeekday || f == fieldYear && reqChar != 'Y' {
			c = it.ch
		}
		if c == 'E' && adjLen < 3 {
			c = 'e'
		}
		if f == fieldHour && g.defaultHour != 0 {
			switch {
			case usesJ || reqChar == g.defaultHour:
				c = g.defaultHour
			case reqChar == 'h' && g.defaultHour == 'K':
				c = 'K'
			case reqChar == 'H' && g.defaultHour == 'k':
				c = 'k'
			case reqChar == 'k' && g.defaultHour == 'H':
				c = 'H'
			case reqChar == 'K' && g.defaultHour == 'h':
				c = 'h'
			}
		}
		out = appendItem(out, item{
			ch: c,
			n:  adjLen,
		})
	}
	return out
}

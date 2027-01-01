// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package date

import (
	"strconv"
	"strings"
	"sync"

	"github.com/hajimehoshi/ekuma/internal/intl/calendar"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/intl/number"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/temporal"
	"github.com/hajimehoshi/ekuma/internal/unicode/cldr"
)

// Part is a part of a formatted date, with the type of the parts of formatToParts.
type Part struct {
	Type  string
	Value string
}

// localTime is the fields of a date and time in a calendar.
type localTime struct {
	// year is the arithmetic year, where 0 is 1 BC in the Gregorian calendar.
	year int64
	// era is the CLDR key of the era, and eraYear the year in it, which is the year of the
	// sexagenary cycle for the Chinese and the Korean calendar.
	era      string
	eraCycle int64
	eraYear  int64
	// gregorianEra reports whether the era is one of the Gregorian calendar.
	gregorianEra bool
	// relatedYear is the Gregorian year in which the year starts.
	relatedYear int64
	// month is the number of the month in the CLDR data, which is the number of its month
	// code except in the Hebrew calendar, and numericMonth the number that a numeric month
	// shows, which is the ordinal month in the Hebrew calendar.
	month        int
	numericMonth int
	// leapMonth reports whether the month is a leap month of the Chinese or the Korean
	// calendar, and leapYear whether the year is a Hebrew leap year.
	leapMonth   bool
	leapYear    bool
	day         int
	weekday     int // 0 for Sunday
	hour        int
	minute      int
	second      int
	millisecond int
}

// cldrEras maps the eras of the calendars to the keys of their names in CLDR.
var cldrEras = map[string]string{
	"buddhist/be":         "0",
	"coptic/am":           "1",
	"ethioaa/aa":          "0",
	"ethiopic/aa":         "0",
	"ethiopic/am":         "1",
	"hebrew/am":           "0",
	"indian/shaka":        "0",
	"islamic-civil/ah":    "0",
	"islamic-civil/bh":    "1",
	"islamic-tbla/ah":     "0",
	"islamic-tbla/bh":     "1",
	"islamic-umalqura/ah": "0",
	"islamic-umalqura/bh": "1",
	"japanese/meiji":      "232",
	"japanese/taisho":     "233",
	"japanese/showa":      "234",
	"japanese/heisei":     "235",
	"japanese/reiwa":      "236",
	"persian/ap":          "0",
	"roc/broc":            "0",
	"roc/roc":             "1",
}

// localTime returns the local time of t milliseconds since the epoch in the calendar of fm.
func (fm *Formatter) localTime(t int64) localTime {
	lt := civil(t)
	lt.numericMonth = lt.month
	lt.relatedYear = lt.year
	lt.eraYear = lt.year
	lt.era = "1"
	if lt.year <= 0 {
		lt.era = "0"
		lt.eraYear = 1 - lt.year
	}
	if fm.cal == nil {
		return lt
	}
	d := fm.cal.Date(temporal.FloorDiv(t, msPerDay))
	lt.year = int64(d.Year)
	lt.eraYear = int64(d.EraYear)
	lt.day = d.Day
	lt.month = d.MonthCode.Number
	lt.numericMonth = d.MonthCode.Number
	switch id := fm.cal.ID(); id {
	case "chinese", "dangi":
		lt.relatedYear = int64(d.Year)
		lt.eraYear = temporal.FloorMod(int64(d.Year)-4, 60) + 1
		lt.leapMonth = d.MonthCode.Leap
	case "hebrew":
		// CLDR numbers the Hebrew months as in a leap year, with Adar II as Adar.
		if d.MonthCode.Leap || d.MonthCode.Number > 5 {
			lt.month++
		}
		lt.leapYear = d.InLeapYear
		lt.numericMonth = d.Month
	}
	//ekuma:bounded-alloc fixed CLDR calendar ID and era name
	//ekuma:bounded-stdlib calendar ID and era are canonical short identifiers
	if e, ok := cldrEras[fm.cal.ID()+"/"+d.Era]; ok {
		lt.era = e
	} else if id := fm.cal.ID(); id == "chinese" || id == "dangi" {
		// Lunar year 1984 starts the 78th sexagenary cycle.
		lt.eraCycle = 78 + temporal.FloorDiv(lt.relatedYear-1984, 60)
		lt.era = strconv.FormatInt(lt.eraCycle, 10)
	} else if d.Era == "" {
		lt.era = ""
	} else {
		// The Japanese calendar uses the eras of the Gregorian calendar before Meiji.
		lt.gregorianEra = true
	}
	return lt
}

// civil returns the local time of t milliseconds since the epoch.
func civil(t int64) localTime {
	days := temporal.FloorDiv(t, msPerDay)
	ms := t - days*msPerDay
	d := temporal.EpochDaysToISODate(days)
	wd := int((days%7 + 11) % 7)
	return localTime{
		year:    int64(d.Year),
		month:   d.Month,
		day:     d.Day,
		weekday: wd,
		//ekuma:bounded-narrow bounded JS Date civil year/month/day/time fields
		hour:        int(ms / 3600000),
		minute:      int(ms / 60000 % 60),
		second:      int(ms / 1000 % 60),
		millisecond: int(ms % 1000),
	}
}

// weekdayKeys are the CLDR keys of the days of the week from Sunday.
var weekdayKeys = [7]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// Formatter formats dates with a format.
type Formatter struct {
	f *Format
	// cal is the calendar, or nil for the Gregorian and the ISO 8601 calendar.
	cal             *calendar.Calendar
	data            *localeData
	digits          []string
	numberingSystem string
	minus           string
	zones           *zoneFormatter
	tz              temporal.TimeZone
	// dayPeriodRules are the rules of the flexible day periods of the locale, or nil.
	dayPeriodRules       []dayPeriodRule
	dayPeriodRulesLoaded bool
	// ranges is the range format, created when it is first needed.
	ranges *rangeFormat
}

// NewFormatter returns a formatter of f with the numbering system nu in the time zone tz.
func NewFormatter(f *Format, nu string, tz temporal.TimeZone) *Formatter {
	t := f.tag
	d := localeDataFor(locale.DataLocale(t.BaseName(poll.Bounded)), f.calendar)
	digits := number.DigitsOf(nu)
	var rules []dayPeriodRule
	var rulesLoaded bool
	if f.items.hasField('B') {
		rules = dayPeriodRulesOf(t)
		rulesLoaded = true
	}
	return &Formatter{
		f:               f,
		cal:             calendar.Lookup(f.calendar),
		data:            d,
		digits:          digits,
		numberingSystem: nu,
		zones: &zoneFormatter{
			data:   d,
			region: t.EffectiveRegion(),
			digits: digits,
		},
		tz:                   tz,
		dayPeriodRules:       rules,
		dayPeriodRulesLoaded: rulesLoaded,
	}
}

// FormatSkeleton formats t (Unix milliseconds) with ICU's default skeleton
// matching and the locale's original spacing.
func FormatSkeleton(l, cal, nu, skeleton string, tz temporal.TimeZone, t int64) string {
	tag := parseLocale(l).WithKeyword("nu", nu)
	p := generatorFor(tag, cal).bestPattern(skeleton, matchOptions{})
	f := newFormat(tag, cal, p)
	f.numbers = f.patternNumbers(p)
	return NewFormatter(f, nu, tz).FormatLocaleText(t)
}

// FormatLocaleText formats the instant t in Unix milliseconds with the locale's original spacing.
func (fm *Formatter) FormatLocaleText(t int64) string {
	var b poll.StringBuilder
	//ekuma:bounded-loop concatenates parts of a fixed CLDR date-time pattern
	for _, part := range fm.formatItems(fm.f.items, t, false, fm.f.numbers) {
		b.WriteString(poll.Bounded, part.Value)
	}
	return b.String()
}

// Format returns the parts of the date t milliseconds since the epoch. A plain date is
// formatted as wall-clock time, without a time zone.
func (fm *Formatter) Format(t int64, plain bool) []Part {
	parts := fm.formatItems(fm.f.items, t, plain, fm.f.numbers)
	//ekuma:bounded-loop post-processes parts of a fixed CLDR date-time pattern
	for i := range parts {
		parts[i].Value = webCompatible(parts[i].Value)
	}
	return parts
}

// zoneAt returns the time zone at t, which is UTC for a plain date.
func (fm *Formatter) zoneAt(t int64, plain bool) zoneAt {
	tz := fm.tz
	if plain {
		tz = temporal.UTC
	}
	return zoneAt{
		tz:     tz,
		t:      t,
		offset: offsetAt(tz, t),
	}
}

func (fm *Formatter) formatItems(items pattern, t int64, plain bool, numbers string) []Part {
	za := fm.zoneAt(t, plain)
	lt := fm.localTime(t + za.offset)
	hasMinute, hasSecond := false, false
	//ekuma:bounded-loop formats items of a fixed CLDR date-time pattern
	for _, it := range items {
		switch it.ch {
		case 'm':
			hasMinute = true
		case 's':
			hasSecond = true
		}
	}
	var parts []Part
	lit := func(s string) {
		if n := len(parts); n > 0 && parts[n-1].Type == "literal" {
			parts[n-1].Value += s
			return
		}
		parts = append(parts, Part{Type: "literal", Value: s})
	}
	//ekuma:bounded-loop formats items of a fixed CLDR date-time pattern
	for _, it := range items {
		if it.ch == 0 {
			lit(it.lit)
			continue
		}
		typ, v := fm.field(it, lt, za, hasMinute, hasSecond, numbers)
		if typ == "literal" {
			lit(v)
			continue
		}
		parts = append(parts, Part{Type: typ, Value: v})
	}
	return parts
}

func (fm *Formatter) formatFieldParts(items pattern, t int64, plain bool, numbers string) []fieldPart {
	za := fm.zoneAt(t, plain)
	lt := fm.localTime(t + za.offset)
	hasMinute, hasSecond := false, false
	//ekuma:bounded-loop formats items of a fixed CLDR date-time pattern
	for _, it := range items {
		switch it.ch {
		case 'm':
			hasMinute = true
		case 's':
			hasSecond = true
		}
	}
	//ekuma:bounded-alloc CLDR date pattern has bounded field count
	out := make([]fieldPart, 0, len(items))
	lit := func(s string) {
		if n := len(out); n > 0 && out[n-1].Type == "literal" {
			out[n-1].Value += s
			return
		}
		out = append(out, fieldPart{Type: "literal", Value: s})
	}
	//ekuma:bounded-loop formats items of a fixed CLDR date-time pattern
	for _, it := range items {
		if it.ch == 0 {
			lit(it.lit)
			continue
		}
		typ, v := fm.field(it, lt, za, hasMinute, hasSecond, numbers)
		if typ == "literal" {
			lit(v)
			continue
		}
		out = append(out, fieldPart{
			Type: typ, Value: v,
			letter: it.ch,
		})
	}
	return out
}

// webCompatible returns s with the narrow no-break spaces that CLDR puts between times and
// day periods replaced with spaces, as browsers format dates for compatibility with the web.
func webCompatible(s string) string {
	//ekuma:bounded-stdlib operates on short CLDR date pattern
	return strings.ReplaceAll(s, "\u202f", " ")
}

// minusSign returns the locale's minus sign for the formatter's numbering system.
func (fm *Formatter) minusSign() string {
	if fm.minus == "" {
		fm.minus = fm.data.numberSymbol(fm.numberingSystem, "-")
		if fm.minus == "" {
			fm.minus = "-"
		}
	}
	return fm.minus
}

// signedNumWith returns mag in decimal with at least w digits using digits, prefixed with
// the locale's minus sign when neg is true.
func (fm *Formatter) signedNumWith(digits []string, neg bool, mag uint64, w int) string {
	s := number.Transliterate(poll.Bounded, digits, padUint(mag, w))
	if neg {
		//ekuma:bounded-alloc CLDR minus sign and uint64 date-time field digits
		return fm.minusSign() + s
	}
	return s
}

// signedNum returns mag in decimal with at least w digits in the numbering system, prefixed
// with the locale's minus sign when neg is true.
func (fm *Formatter) signedNum(neg bool, mag uint64, w int) string {
	return fm.signedNumWith(fm.digits, neg, mag, w)
}

// num returns n in decimal with at least w digits in the numbering system.
func (fm *Formatter) num(n int64, w int) string {
	return fm.signedNum(n < 0, absUint64(n), w)
}

func (fm *Formatter) dateDigits(numbers string) []string {
	if numbers == "hanidec" {
		return hanidecDigits()
	}
	return fm.digits
}

func (fm *Formatter) dateSignedNum(numbers string, neg bool, mag uint64, w int) string {
	return fm.signedNumWith(fm.dateDigits(numbers), neg, mag, w)
}

func (fm *Formatter) dateNum(numbers string, n int64, w int) string {
	return fm.dateSignedNum(numbers, n < 0, absUint64(n), w)
}

// name returns the calendar name with the key, falling back to the other context.
//
//ekuma:bounded-recursion recurses at most once falling back from standalone to format (depth <= 2)
func (fm *Formatter) name(kind, ctx, width, key string) string {
	//ekuma:bounded-alloc fixed-width CLDR calendar name lookup key
	if v, ok := fm.data.calendar(kind + ctx + width + key); ok {
		return v
	}
	other := "f"
	if ctx == "f" {
		other = "s"
	}
	//ekuma:bounded-alloc fixed-width CLDR calendar name lookup key
	if v, ok := fm.data.calendar(kind + other + width + key); ok {
		return v
	}
	if width == "s" {
		return fm.name(kind, ctx, "a", key)
	}
	return key
}

// nameWidth returns the width letter of the records for a text field of length n.
func nameWidth(n int) string {
	switch n {
	case 4:
		return "w"
	case 5:
		return "n"
	case 6:
		return "s"
	}
	return "a"
}

func (fm *Formatter) field(it item, lt localTime, za zoneAt, hasMinute, hasSecond bool, numbers string) (string, string) {
	n := it.n
	switch it.ch {
	case 'G':
		switch fm.f.calendar {
		case "chinese", "dangi":
			return "era", fm.dateNum(numbers, lt.eraCycle, 1)
		}
		w := "a"
		switch n {
		case 4:
			w = "n"
		case 5:
			w = "r"
		}
		if lt.gregorianEra {
			//ekuma:bounded-alloc short CLDR era lookup key
			v, ok := fm.data.lookup(cldr.GregorianData, "E"+w+lt.era)
			if !ok {
				//ekuma:bounded-alloc short CLDR era lookup key
				v, _ = fm.data.lookup(cldr.GregorianData, "Ea"+lt.era)
			}
			return "era", v
		}
		//ekuma:bounded-alloc short CLDR era lookup key
		v, ok := fm.data.calendar("E" + w + lt.era)
		if !ok {
			//ekuma:bounded-alloc short CLDR era lookup key
			v, _ = fm.data.calendar("Ea" + lt.era)
		}
		return "era", v
	case 'y', 'Y':
		// The year of ECMA-402 is the calendar year, even where CLDR has the week-based "Y".
		y := lt.eraYear
		if numbers == "y=jpanyear" {
			if y == 1 && !lt.gregorianEra {
				return "year", "元"
			}
			return "year", fm.num(y, 1)
		}
		if n == 2 {
			return "year", fm.dateSignedNum(numbers, y < 0, absUint64(y)%100, 2)
		}
		return "year", fm.dateNum(numbers, y, n)
	case 'u', 'r':
		y := lt.year
		typ := "year"
		if it.ch == 'r' {
			y = lt.relatedYear
			typ = "relatedYear"
		}
		return typ, fm.dateNum(numbers, y, n)
	case 'U':
		if v, ok := fm.data.calendar("U" + strconv.FormatInt(lt.eraYear, 10)); ok {
			return "yearName", v
		}
		return "yearName", fm.dateNum(numbers, lt.eraYear, 1)
	case 'M', 'L':
		ctx := "f"
		if it.ch == 'L' {
			ctx = "s"
		}
		if n <= 2 {
			if numbers == "M=romanlow" && it.ch == 'M' && lt.numericMonth >= 1 && lt.numericMonth <= len(romanLowMonths) {
				return "month", fm.leapMonth(lt, "n", "l", romanLowMonths[lt.numericMonth-1])
			}
			return "month", fm.leapMonth(lt, "n", "l", fm.dateNum(numbers, int64(lt.numericMonth), n))
		}
		key := strconv.Itoa(lt.month)
		if lt.leapYear && lt.month == 7 {
			if v, ok := fm.data.calendar("M" + ctx + nameWidth(n) + key + "-yeartype-leap"); ok {
				return "month", v
			}
		}
		return "month", fm.leapMonth(lt, ctx, nameWidth(n), fm.name("M", ctx, nameWidth(n), key))
	case 'd':
		if numbers == "d=hanidays" {
			return "day", hanDays[lt.day-1]
		}
		return "day", fm.dateNum(numbers, int64(lt.day), n)
	case 'E', 'c', 'e':
		if it.ch != 'E' && n <= 2 {
			d := (lt.weekday-locale.FirstDayOfWeek(fm.f.tag)+7)%7 + 1
			w := n
			if it.ch == 'c' {
				w = 1
			}
			return "weekday", fm.dateNum(numbers, int64(d), w)
		}
		ctx := "f"
		if it.ch == 'c' {
			ctx = "s"
		}
		return "weekday", fm.name("D", ctx, nameWidth(n), weekdayKeys[lt.weekday])
	case 'Q', 'q':
		q := (lt.month-1)/3 + 1
		if n <= 2 {
			return "quarter", fm.dateNum(numbers, int64(q), n)
		}
		ctx := "f"
		if it.ch == 'q' {
			ctx = "s"
		}
		return "quarter", fm.name("Q", ctx, nameWidth(n), strconv.Itoa(q))
	case 'a':
		return "dayPeriod", fm.ampm(lt.hour, n)
	case 'b':
		key := ""
		switch {
		case lt.hour == 12 && lt.minute == 0 && lt.second == 0:
			key = "noon"
		case lt.hour == 0 && lt.minute == 0 && lt.second == 0:
			key = "midnight"
		}
		if key != "" {
			if v, ok := fm.data.calendar("Pf" + periodWidth(n) + key); ok {
				return "dayPeriod", v
			}
		}
		return "dayPeriod", fm.ampm(lt.hour, n)
	case 'B':
		return "dayPeriod", fm.flexibleDayPeriod(lt, n, hasMinute, hasSecond)
	case 'h':
		h := lt.hour % 12
		if h == 0 {
			h = 12
		}
		return "hour", fm.num(int64(h), n)
	case 'K':
		return "hour", fm.num(int64(lt.hour%12), n)
	case 'H':
		return "hour", fm.num(int64(lt.hour), n)
	case 'k':
		h := lt.hour
		if h == 0 {
			h = 24
		}
		return "hour", fm.num(int64(h), n)
	case 'm':
		return "minute", fm.num(int64(lt.minute), n)
	case 's':
		return "second", fm.num(int64(lt.second), n)
	case 'S':
		s := padUint(uint64(lt.millisecond), 3)
		//ekuma:bounded-loop pads fractional seconds to pattern S width (<= 3 digits)
		for len(s) < n {
			s += "0"
		}
		return "fractionalSecond", number.Transliterate(poll.Bounded, fm.digits, s[:n])
	case 'z', 'v', 'V', 'O':
		return "timeZoneName", fm.zones.format(it.ch, n, za)
	}
	//ekuma:bounded-stdlib pads fractional second to <= 9 digits
	return "unknown", strings.Repeat(string(it.ch), n)
}

var hanidecDigits = sync.OnceValue(func() []string {
	return number.DigitsOf("hanidec")
})

// romanLowMonths are the months 1..13 in CLDR's romanlow numbering system.
var romanLowMonths = [...]string{
	"i", "ii", "iii", "iv", "v", "vi", "vii", "viii", "ix", "x", "xi", "xii", "xiii",
}

// hanDays are the days of a lunar month in CLDR's hanidays numbering system.
var hanDays = [...]string{
	"初一", "初二", "初三", "初四", "初五", "初六", "初七", "初八", "初九", "初十",
	"十一", "十二", "十三", "十四", "十五", "十六", "十七", "十八", "十九", "二十",
	"廿一", "廿二", "廿三", "廿四", "廿五", "廿六", "廿七", "廿八", "廿九", "三十",
}

// leapMonth returns the month name or number v with the pattern of leap months of the context
// and the width when the month of lt is a leap month.
func (fm *Formatter) leapMonth(lt localTime, ctx, width, v string) string {
	if !lt.leapMonth {
		return v
	}
	//ekuma:bounded-alloc short CLDR leap-month lookup key
	p, ok := fm.data.calendar("L" + ctx + width + "leap")
	if !ok && ctx != "n" {
		//ekuma:bounded-alloc short CLDR leap-month lookup key
		p, ok = fm.data.calendar("L" + ctx + "aleap")
	}
	if !ok {
		return v
	}
	//ekuma:bounded-stdlib p is a CLDR leap-month pattern
	return strings.Replace(p, "{0}", v, 1)
}

func absUint64(x int64) uint64 {
	if x < 0 {
		return uint64(-x)
	}
	return uint64(x)
}

// periodWidth returns the width letter of the records for a day period field of length n.
func periodWidth(n int) string {
	switch n {
	case 4:
		return "w"
	case 5:
		return "n"
	}
	return "a"
}

// ampm returns the name of the half of the day of hour.
func (fm *Formatter) ampm(hour, n int) string {
	key := "am"
	if hour >= 12 {
		key = "pm"
	}
	if v, ok := fm.data.calendar("Pf" + periodWidth(n) + key); ok {
		return v
	}
	v, _ := fm.data.calendar("Pfa" + key)
	return v
}

// dayPeriodRule is a rule of the flexible day periods.
type dayPeriodRule struct {
	name string
	// at is the hour of a period at an hour, or -1.
	at int
	// from and before are the hours of a period of hours.
	from, before int
}

// dayPeriodRulesOf returns the rules of the day periods of the locale tag t, or nil when it
// has none.
func dayPeriodRulesOf(t locale.Tag) []dayPeriodRule {
	l := t.BaseName(poll.Bounded)
	//ekuma:bounded-loop walks resolved available CLDR locale subtags and parses fixed CLDR day period rules
	for {
		if v, ok := cldr.DayPeriodRules.Lookup(l); ok {
			var rules []dayPeriodRule
			//ekuma:bounded-loop walks resolved available CLDR locale subtags and parses fixed CLDR day period rules
			//ekuma:bounded-stdlib v is a fixed CLDR day-period rule table entry
			for r := range strings.SplitSeq(v, ";") {
				//ekuma:bounded-stdlib r is a CLDR day-period rule string
				f := strings.Fields(r)
				rule := dayPeriodRule{
					name: f[0],
					at:   -1,
				}
				if len(f) == 2 {
					rule.at, _ = strconv.Atoi(f[1])
				} else {
					rule.from, _ = strconv.Atoi(f[1])
					rule.before, _ = strconv.Atoi(f[2])
				}
				rules = append(rules, rule)
			}
			return rules
		}
		//ekuma:bounded-stdlib scans short CLDR day-period locale key
		i := strings.LastIndexByte(l, '-')
		if i < 0 {
			return nil
		}
		l = l[:i]
	}
}

// periodOfHour returns the name of the day period of the hour.
func periodOfHour(rules []dayPeriodRule, hour int) string {
	//ekuma:bounded-loop scans fixed CLDR day period rules for one locale (<= 8 rules)
	for _, r := range rules {
		if r.at >= 0 {
			continue
		}
		if r.from < r.before {
			if r.from <= hour && hour < r.before {
				return r.name
			}
		} else if hour >= r.from || hour < r.before {
			return r.name
		}
	}
	if hour < 12 {
		return "am"
	}
	return "pm"
}

// hasRule reports whether rules have a period at an hour with the name.
func hasRule(rules []dayPeriodRule, name string) bool {
	//ekuma:bounded-loop scans fixed CLDR day period rules for one locale (<= 8 rules)
	for _, r := range rules {
		if r.at >= 0 && r.name == name {
			return true
		}
	}
	return false
}

// flexibleDayPeriod returns the flexible day period of lt.
func (fm *Formatter) flexibleDayPeriod(lt localTime, n int, hasMinute, hasSecond bool) string {
	if !fm.dayPeriodRulesLoaded {
		fm.dayPeriodRules = dayPeriodRulesOf(fm.f.tag)
		fm.dayPeriodRulesLoaded = true
	}
	rules := fm.dayPeriodRules
	if rules == nil {
		return fm.ampm(lt.hour, n)
	}
	minute, second := 0, 0
	if hasMinute {
		minute = lt.minute
	}
	if hasSecond {
		second = lt.second
	}
	var period string
	switch {
	case lt.hour == 12 && minute == 0 && second == 0 && hasRule(rules, "noon"):
		period = "noon"
	case lt.hour == 0 && minute == 0 && second == 0 && hasRule(rules, "midnight"):
		period = "midnight"
	default:
		period = periodOfHour(rules, lt.hour)
	}
	lookup := func(p string) (string, bool) {
		if p == "am" || p == "pm" || p == "midnight" {
			return "", false
		}
		//ekuma:bounded-alloc short CLDR day-period lookup key
		return fm.data.calendar("Pf" + periodWidth(n) + p)
	}
	v, ok := lookup(period)
	if !ok {
		period = periodOfHour(rules, lt.hour)
		v, ok = lookup(period)
	}
	if !ok {
		return fm.ampm(lt.hour, n)
	}
	return v
}

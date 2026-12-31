// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package date

import (
	"strings"

	"github.com/hajimehoshi/ekuma/internal/cache"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/poll"
)

// parseLocale parses l as a BCP 47 locale tag, falling back to "und" if invalid.
func parseLocale(l string) locale.Tag {
	if t, ok := locale.Parse(poll.Bounded, l); ok {
		return t
	}
	return locale.Tag{Language: "und"}
}

// Components are the date and time components of a format, with the values of the options
// of Intl.DateTimeFormat. An empty string or a zero FractionalSecondDigits is an absent
// component.
type Components struct {
	Weekday                string
	Era                    string
	Year                   string
	Month                  string
	Day                    string
	DayPeriod              string
	Hour                   string
	Minute                 string
	Second                 string
	FractionalSecondDigits int
	TimeZoneName           string
}

// Format is a pattern for formatting dates and times in a locale and a calendar.
type Format struct {
	// tag is the parsed available locale, with its Unicode extension keywords.
	tag      locale.Tag
	calendar string
	// hourCycle is the hour cycle of the pattern, or empty when it has no hour.
	hourCycle string
	items     pattern
	// numbers is the pattern's field-specific numbering override, if any.
	numbers      string
	monthDayOnly bool
}

// ForPlainMonthDay returns a format whose ranges omit reference years and eras.
func (f Format) ForPlainMonthDay() *Format {
	f.monthDayOnly = true
	return &f
}

// hourLetters maps the hour cycles to their pattern letters.
var hourLetters = map[string]byte{
	"h11": 'K',
	"h12": 'h',
	"h23": 'H',
	"h24": 'k',
}

// hourCycleOf returns the hour cycle of the first hour field of the pattern items, or an empty
// string when it has none.
func hourCycleOf(items pattern) string {
	//ekuma:bounded-loop scans items of a fixed CLDR date-time pattern
	for _, it := range items {
		if hc := metaOf(it.ch).hourCycle; hc != "" {
			return hc
		}
	}
	return ""
}

// replaceHourCycle replaces the hour letters of the pattern p with that of the hour cycle hc,
// putting a space between a day and an hour that follows it immediately.
func replaceHourCycle(p pattern, hc string) pattern {
	//ekuma:bounded-stdlib hc is a 3-byte BCP 47 hourCycle ("h11", "h12", "h23", "h24")
	c, ok := hourLetters[hc]
	if !ok {
		return p
	}
	//ekuma:bounded-alloc CLDR date pattern has bounded token count
	out := make(pattern, 0, len(p))
	var last byte
	//ekuma:bounded-loop replaces hour letters in a fixed CLDR date-time pattern
	for _, it := range p {
		if metaOf(it.ch).hourCycle != "" {
			if last == 'd' {
				out = appendItem(out, item{lit: " "})
			}
			it.ch = c
			out = appendItem(out, it)
		} else {
			out = appendItem(out, it)
		}
		last = it.ch
	}
	return out
}

// skeletonFor returns the skeleton for the components c with the hour cycle hc.
func skeletonFor(c Components, hc string) string {
	var b poll.StringBuilder
	switch c.Weekday {
	case "narrow":
		b.WriteString(poll.Bounded, "EEEEE")
	case "long":
		b.WriteString(poll.Bounded, "EEEE")
	case "short":
		b.WriteString(poll.Bounded, "EEE")
	}
	switch c.Era {
	case "narrow":
		b.WriteString(poll.Bounded, "GGGGG")
	case "long":
		b.WriteString(poll.Bounded, "GGGG")
	case "short":
		b.WriteString(poll.Bounded, "GGG")
	}
	switch c.Year {
	case "2-digit":
		b.WriteString(poll.Bounded, "yy")
	case "numeric":
		b.AppendByte(poll.Bounded, 'y')
	}
	switch c.Month {
	case "narrow":
		b.WriteString(poll.Bounded, "MMMMM")
	case "long":
		b.WriteString(poll.Bounded, "MMMM")
	case "short":
		b.WriteString(poll.Bounded, "MMM")
	case "2-digit":
		b.WriteString(poll.Bounded, "MM")
	case "numeric":
		b.AppendByte(poll.Bounded, 'M')
	}
	switch c.Day {
	case "2-digit":
		b.WriteString(poll.Bounded, "dd")
	case "numeric":
		b.AppendByte(poll.Bounded, 'd')
	}
	switch c.DayPeriod {
	case "narrow":
		b.WriteString(poll.Bounded, "BBBBB")
	case "long":
		b.WriteString(poll.Bounded, "BBBB")
	case "short":
		b.AppendByte(poll.Bounded, 'B')
	}
	//ekuma:bounded-stdlib hc is a 3-byte BCP 47 hourCycle
	if h := hourLetters[hc]; h != 0 {
		switch c.Hour {
		case "2-digit":
			b.AppendByte(poll.Bounded, h)
			b.AppendByte(poll.Bounded, h)
		case "numeric":
			b.AppendByte(poll.Bounded, h)
		}
	}
	switch c.Minute {
	case "2-digit":
		b.WriteString(poll.Bounded, "mm")
	case "numeric":
		b.AppendByte(poll.Bounded, 'm')
	}
	switch c.Second {
	case "2-digit":
		b.WriteString(poll.Bounded, "ss")
	case "numeric":
		b.AppendByte(poll.Bounded, 's')
	}
	//ekuma:bounded-loop emits FractionalSecondDigits 'S' letters (<= 3)
	for range c.FractionalSecondDigits {
		b.AppendByte(poll.Bounded, 'S')
	}
	switch c.TimeZoneName {
	case "long":
		b.WriteString(poll.Bounded, "zzzz")
	case "short":
		b.AppendByte(poll.Bounded, 'z')
	case "longOffset":
		b.WriteString(poll.Bounded, "OOOO")
	case "shortOffset":
		b.AppendByte(poll.Bounded, 'O')
	case "longGeneric":
		b.WriteString(poll.Bounded, "vvvv")
	case "shortGeneric":
		b.AppendByte(poll.Bounded, 'v')
	}
	return b.String()
}

type formatCacheKey struct {
	locale string
	cal    string
	hc     string
	nu     string
	comp   Components
}

type styleFormatCacheKey struct {
	locale    string
	cal       string
	hc        string
	nu        string
	dateStyle string
	timeStyle string
}

const maxFormatCache = 128

var (
	formatCache = cache.TwoGen[formatCacheKey, *Format]{
		Max: maxFormatCache,
	}
	styleFormatCache = cache.TwoGen[styleFormatCacheKey, *Format]{
		Max: maxFormatCache,
	}
)

// NewFormat returns the format for the components c in the available locale l, calendar cal,
// hour cycle hc, and numbering system nu.
func NewFormat(l, cal, hc, nu string, c Components) *Format {
	k := formatCacheKey{
		locale: l,
		cal:    cal,
		hc:     hc,
		nu:     nu,
		comp:   c,
	}
	if f, ok := formatCache.Get(k); ok {
		return f
	}
	//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
	l = strings.Clone(l)
	//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
	cal = strings.Clone(cal)
	//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
	hc = strings.Clone(hc)
	//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
	nu = strings.Clone(nu)
	k = formatCacheKey{
		locale: l,
		cal:    cal,
		hc:     hc,
		nu:     nu,
		comp: Components{
			//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
			Weekday: strings.Clone(c.Weekday),
			//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
			Era: strings.Clone(c.Era),
			//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
			Year: strings.Clone(c.Year),
			//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
			Month: strings.Clone(c.Month),
			//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
			Day: strings.Clone(c.Day),
			//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
			DayPeriod: strings.Clone(c.DayPeriod),
			//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
			Hour: strings.Clone(c.Hour),
			//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
			Minute: strings.Clone(c.Minute),
			//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
			Second:                 strings.Clone(c.Second),
			FractionalSecondDigits: c.FractionalSecondDigits,
			//ekuma:bounded-stdlib clones bounded CLDR format cache keys on miss
			TimeZoneName: strings.Clone(c.TimeZoneName),
		},
	}
	t := parseLocale(l)
	if nu != "" {
		t = t.WithKeyword("nu", nu)
	}
	f := newFormatForTag(t, cal, hc, k.comp)
	return formatCache.Store(k, f)
}

func newFormatForTag(t locale.Tag, cal, hc string, c Components) *Format {
	g := generatorFor(t, cal)
	p := g.bestPattern(skeletonFor(c, hc), matchOptions{
		hourLength: true,
	})
	f := newFormat(t, cal, replaceHourCycle(p, hc))
	f.numbers = f.patternNumbers(f.items)
	return f
}

// patternNumbers returns the numbering override for a component or interval pattern.
func (f *Format) patternNumbers(p pattern) string {
	if f.calendar == "japanese" && f.tag.Language == "ja" && p.hasLiteralRune('年') {
		return "y=jpanyear"
	}
	return ""
}

func newFormat(t locale.Tag, cal string, items pattern) *Format {
	return &Format{
		tag:       t,
		calendar:  cal,
		hourCycle: hourCycleOf(items),
		items:     items,
	}
}

// styleLetter returns the letter of the records for the style s.
func styleLetter(s string) string {
	switch s {
	case "full":
		return "f"
	case "long":
		return "l"
	case "medium":
		return "m"
	}
	return "s"
}

// NewStyleFormat returns the format for dateStyle and timeStyle (either may be empty) in the
// available locale l, calendar cal, hour cycle hc, and numbering system nu.
func NewStyleFormat(l, cal, hc, nu, dateStyle, timeStyle string) *Format {
	k := styleFormatCacheKey{
		locale:    l,
		cal:       cal,
		hc:        hc,
		nu:        nu,
		dateStyle: dateStyle,
		timeStyle: timeStyle,
	}
	if f, ok := styleFormatCache.Get(k); ok {
		return f
	}
	//ekuma:bounded-stdlib clones bounded CLDR style format cache keys on miss
	l = strings.Clone(l)
	//ekuma:bounded-stdlib clones bounded CLDR style format cache keys on miss
	cal = strings.Clone(cal)
	//ekuma:bounded-stdlib clones bounded CLDR style format cache keys on miss
	hc = strings.Clone(hc)
	//ekuma:bounded-stdlib clones bounded CLDR style format cache keys on miss
	nu = strings.Clone(nu)
	//ekuma:bounded-stdlib clones bounded CLDR style format cache keys on miss
	dateStyle = strings.Clone(dateStyle)
	//ekuma:bounded-stdlib clones bounded CLDR style format cache keys on miss
	timeStyle = strings.Clone(timeStyle)
	k = styleFormatCacheKey{
		locale:    l,
		cal:       cal,
		hc:        hc,
		nu:        nu,
		dateStyle: dateStyle,
		timeStyle: timeStyle,
	}
	t := parseLocale(l)
	if nu != "" {
		t = t.WithKeyword("nu", nu)
	}
	var d *localeData
	var g *generator
	if timeStyle != "" {
		g = generatorFor(t, cal)
		d = g.data
	} else {
		d = localeDataFor(locale.DataLocale(t.BaseName(poll.Bounded)), cal)
	}
	var p pattern
	if dateStyle != "" {
		raw, _ := d.calendar("F" + styleLetter(dateStyle))
		p = parsePattern(raw)
	}
	if timeStyle != "" {
		tp := g.timeStylePattern(timeStyle, hc)
		if dateStyle == "" {
			p = tp
		} else {
			glue, ok := d.calendar("A" + styleLetter(dateStyle))
			if !ok {
				glue, _ = d.calendar("C" + styleLetter(dateStyle))
			}
			p = substituteMessage(glue, tp, p)
		}
	}
	f := newFormat(t, cal, p)
	if dateStyle != "" {
		f.numbers, _ = d.calendar("N" + styleLetter(dateStyle))
	}
	return styleFormatCache.Store(k, f)
}

func (g *generator) timeStylePattern(style, hc string) pattern {
	raw, _ := g.data.calendar("T" + styleLetter(style))
	p := parsePattern(raw)
	//ekuma:bounded-stdlib hc is a 3-byte BCP 47 hourCycle
	if hourCycleOf(p) == hc {
		return p
	}
	s := newSkeletonItems(p).String()
	//ekuma:bounded-stdlib hc is a 3-byte BCP 47 hourCycle
	c := hourLetters[hc]
	var b poll.StringBuilder
	//ekuma:bounded-loop rewrites hour letters in a fixed CLDR time-style skeleton
	for i := range len(s) {
		m := metaOf(s[i])
		switch {
		case m.calField == calAmPm:
		case m.hourCycle != "":
			b.AppendByte(poll.Bounded, c)
		default:
			b.AppendByte(poll.Bounded, s[i])
		}
	}
	return replaceHourCycle(g.bestPattern(b.String(), matchOptions{
		hourLength: true,
	}), hc)
}

// Components returns the components of f.
func (f *Format) Components() Components {
	var c Components
	width := func(n int) string {
		switch {
		case n == 4:
			return "long"
		case n == 5:
			return "narrow"
		}
		return "short"
	}
	digits := func(n int) string {
		if n == 2 {
			return "2-digit"
		}
		return "numeric"
	}
	//ekuma:bounded-loop extracts ECMA-402 components from a fixed CLDR date-time pattern
	for _, it := range f.items {
		switch metaOf(it.ch).resolvedOptionKey {
		case optWeekday:
			c.Weekday = width(it.n)
		case optWeekdayTextOnly:
			if it.n < 3 {
				continue
			}
			c.Weekday = width(it.n)
		case optEra:
			c.Era = width(it.n)
		case optYear:
			c.Year = digits(it.n)
		case optYearNumeric:
			c.Year = "numeric"
		case optMonth:
			if it.n <= 2 {
				c.Month = digits(it.n)
			} else {
				c.Month = width(it.n)
			}
		case optDay:
			c.Day = digits(it.n)
		case optDayPeriod:
			c.DayPeriod = width(it.n)
		case optHour:
			c.Hour = digits(it.n)
		case optMinute:
			c.Minute = digits(it.n)
		case optSecond:
			c.Second = digits(it.n)
		case optFractionalSecond:
			c.FractionalSecondDigits = it.n
		case optTimeZoneSpecific:
			if it.n == 4 {
				c.TimeZoneName = "long"
			} else {
				c.TimeZoneName = "short"
			}
		case optTimeZoneOffset:
			if it.n == 4 {
				c.TimeZoneName = "longOffset"
			} else {
				c.TimeZoneName = "shortOffset"
			}
		case optTimeZoneGeneric:
			if it.n == 4 {
				c.TimeZoneName = "longGeneric"
			} else {
				c.TimeZoneName = "shortGeneric"
			}
		}
	}
	return c
}

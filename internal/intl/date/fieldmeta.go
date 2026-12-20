// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package date

// skeletonGroup classifies an LDML date pattern letter into date, time, or time zone.
type skeletonGroup uint8

const (
	groupNone skeletonGroup = iota
	groupDate
	groupTime
	groupZone
)

// splitNorm classifies how splitSkeleton normalizes an LDML pattern letter.
type splitNorm uint8

const (
	splitIgnore splitNorm = iota
	splitDateDirect
	splitDateYear
	splitDateMonth
	splitDateWeekday
	splitDateDay
	splitTimeDirect
	splitTimeHour
	splitTimeMinute
	splitTimeDayPeriod
	splitZoneDirect
	splitZoneShort
	splitZoneGeneric
)

// resolvedOptionKey identifies which Components option an LDML pattern letter populates.
type resolvedOptionKey uint8

const (
	optNone resolvedOptionKey = iota
	optWeekday
	optWeekdayTextOnly
	optEra
	optYear
	optYearNumeric
	optMonth
	optDay
	optDayPeriod
	optHour
	optMinute
	optSecond
	optFractionalSecond
	optTimeZoneSpecific
	optTimeZoneOffset
	optTimeZoneGeneric
)

// fieldMeta describes the classification and canonical mappings of an ASCII LDML pattern letter.
type fieldMeta struct {
	calField                int8
	canonicalIntervalLetter byte
	skeletonGroup           skeletonGroup
	widthEquiv              byte
	resolvedOptionKey       resolvedOptionKey
	splitNorm               splitNorm
	hourCycle               string
	intervalKey             bool
}

var fieldMetas = func() [128]fieldMeta {
	var t [128]fieldMeta
	for i := range t {
		t[i].calField = -1
	}

	// Era.
	t['G'] = fieldMeta{
		calField:                calEra,
		canonicalIntervalLetter: 'G',
		skeletonGroup:           groupDate,
		widthEquiv:              'G',
		resolvedOptionKey:       optEra,
		splitNorm:               splitDateDirect,
		intervalKey:             true,
	}

	// Year.
	t['y'] = fieldMeta{
		calField:                calYear,
		canonicalIntervalLetter: 'y',
		skeletonGroup:           groupDate,
		widthEquiv:              'y',
		resolvedOptionKey:       optYear,
		splitNorm:               splitDateYear,
		intervalKey:             true,
	}
	t['Y'] = fieldMeta{
		calField:                calYear,
		canonicalIntervalLetter: 'y',
		skeletonGroup:           groupDate,
		widthEquiv:              'y',
		resolvedOptionKey:       optYear,
		splitNorm:               splitDateDirect,
	}
	t['u'] = fieldMeta{
		calField:                calYear,
		canonicalIntervalLetter: 'y',
		skeletonGroup:           groupDate,
		widthEquiv:              'y',
		resolvedOptionKey:       optYearNumeric,
		splitNorm:               splitDateDirect,
	}
	for _, c := range []byte{'U', 'r'} {
		t[c] = fieldMeta{
			calField:                calYear,
			canonicalIntervalLetter: c,
			skeletonGroup:           groupDate,
			widthEquiv:              c,
			resolvedOptionKey:       optYearNumeric,
			splitNorm:               splitDateDirect,
		}
	}

	// Quarter.
	t['Q'] = fieldMeta{
		calField:                calMonth,
		canonicalIntervalLetter: 'Q',
		skeletonGroup:           groupDate,
		widthEquiv:              'Q',
		splitNorm:               splitDateDirect,
	}
	t['q'] = fieldMeta{
		calField:                calMonth,
		canonicalIntervalLetter: 'Q',
		skeletonGroup:           groupDate,
		widthEquiv:              'Q',
		splitNorm:               splitDateDirect,
	}

	// Month.
	t['M'] = fieldMeta{
		calField:                calMonth,
		canonicalIntervalLetter: 'M',
		skeletonGroup:           groupDate,
		widthEquiv:              'M',
		resolvedOptionKey:       optMonth,
		splitNorm:               splitDateMonth,
		intervalKey:             true,
	}
	t['L'] = fieldMeta{
		calField:                calMonth,
		canonicalIntervalLetter: 'M',
		skeletonGroup:           groupDate,
		widthEquiv:              'M',
		resolvedOptionKey:       optMonth,
		splitNorm:               splitDateDirect,
	}
	t['l'] = fieldMeta{
		calField:                calMonth,
		canonicalIntervalLetter: 'l',
		skeletonGroup:           groupDate,
		widthEquiv:              'l',
		splitNorm:               splitDateDirect,
	}

	// Week.
	for _, c := range []byte{'w', 'W'} {
		t[c] = fieldMeta{
			calField:                calMonth,
			canonicalIntervalLetter: c,
			skeletonGroup:           groupDate,
			widthEquiv:              c,
			splitNorm:               splitDateDirect,
		}
	}

	// Weekday.
	t['E'] = fieldMeta{
		calField:                calDate,
		canonicalIntervalLetter: 'E',
		skeletonGroup:           groupDate,
		widthEquiv:              'E',
		resolvedOptionKey:       optWeekday,
		splitNorm:               splitDateWeekday,
	}
	for _, c := range []byte{'c', 'e'} {
		t[c] = fieldMeta{
			calField:                calDate,
			canonicalIntervalLetter: 'E',
			skeletonGroup:           groupDate,
			widthEquiv:              'E',
			resolvedOptionKey:       optWeekdayTextOnly,
			splitNorm:               splitDateDirect,
		}
	}

	// Day.
	t['d'] = fieldMeta{
		calField:                calDate,
		canonicalIntervalLetter: 'd',
		skeletonGroup:           groupDate,
		widthEquiv:              'd',
		resolvedOptionKey:       optDay,
		splitNorm:               splitDateDay,
		intervalKey:             true,
	}
	for _, c := range []byte{'D', 'F', 'g'} {
		t[c] = fieldMeta{
			calField:                calDate,
			canonicalIntervalLetter: c,
			skeletonGroup:           groupDate,
			widthEquiv:              c,
			splitNorm:               splitDateDirect,
		}
	}

	// Day period.
	t['a'] = fieldMeta{
		calField:                calAmPm,
		canonicalIntervalLetter: 'a',
		skeletonGroup:           groupTime,
		widthEquiv:              'a',
		splitNorm:               splitTimeDayPeriod,
		intervalKey:             true,
	}
	for _, c := range []byte{'b', 'B'} {
		t[c] = fieldMeta{
			calField:                calAmPm,
			canonicalIntervalLetter: c,
			skeletonGroup:           groupTime,
			widthEquiv:              c,
			resolvedOptionKey:       optDayPeriod,
			splitNorm:               splitTimeDirect,
			intervalKey:             true,
		}
	}

	// Hour.
	for _, h := range []struct {
		ch byte
		hc string
	}{
		{ch: 'K', hc: "h11"},
		{ch: 'h', hc: "h12"},
		{ch: 'H', hc: "h23"},
		{ch: 'k', hc: "h24"},
	} {
		t[h.ch] = fieldMeta{
			calField:                calHour,
			canonicalIntervalLetter: h.ch,
			skeletonGroup:           groupTime,
			widthEquiv:              h.ch,
			resolvedOptionKey:       optHour,
			splitNorm:               splitTimeHour,
			hourCycle:               h.hc,
			intervalKey:             true,
		}
	}
	for _, c := range []byte{'j', 'J', 'C'} {
		t[c] = fieldMeta{
			calField:                calHour,
			canonicalIntervalLetter: c,
			skeletonGroup:           groupTime,
			widthEquiv:              c,
			splitNorm:               splitTimeDirect,
		}
	}

	// Minute, second, fractional second.
	t['m'] = fieldMeta{
		calField:                calMinute,
		canonicalIntervalLetter: 'm',
		skeletonGroup:           groupTime,
		widthEquiv:              'm',
		resolvedOptionKey:       optMinute,
		splitNorm:               splitTimeMinute,
		intervalKey:             true,
	}
	t['s'] = fieldMeta{
		calField:                calSecond,
		canonicalIntervalLetter: 's',
		skeletonGroup:           groupTime,
		widthEquiv:              's',
		resolvedOptionKey:       optSecond,
		splitNorm:               splitTimeDirect,
		intervalKey:             true,
	}
	t['S'] = fieldMeta{
		calField:                calMillisecond,
		canonicalIntervalLetter: 'S',
		skeletonGroup:           groupTime,
		widthEquiv:              'S',
		resolvedOptionKey:       optFractionalSecond,
		splitNorm:               splitTimeDirect,
	}
	t['A'] = fieldMeta{
		calField:                calMillisecond,
		canonicalIntervalLetter: 'A',
		skeletonGroup:           groupTime,
		widthEquiv:              'A',
		splitNorm:               splitTimeDirect,
	}

	// Time zone.
	t['z'] = fieldMeta{
		calField:                -1,
		canonicalIntervalLetter: 'z',
		skeletonGroup:           groupZone,
		widthEquiv:              'z',
		resolvedOptionKey:       optTimeZoneSpecific,
		splitNorm:               splitZoneShort,
	}
	t['v'] = fieldMeta{
		calField:                -1,
		canonicalIntervalLetter: 'v',
		skeletonGroup:           groupZone,
		widthEquiv:              'v',
		resolvedOptionKey:       optTimeZoneGeneric,
		splitNorm:               splitZoneGeneric,
	}
	t['V'] = fieldMeta{
		calField:                -1,
		canonicalIntervalLetter: 'V',
		skeletonGroup:           groupZone,
		widthEquiv:              'V',
		resolvedOptionKey:       optTimeZoneGeneric,
		splitNorm:               splitZoneDirect,
	}
	for _, c := range []byte{'O', 'Z'} {
		t[c] = fieldMeta{
			calField:                -1,
			canonicalIntervalLetter: c,
			skeletonGroup:           groupZone,
			widthEquiv:              c,
			resolvedOptionKey:       optTimeZoneOffset,
			splitNorm:               splitZoneDirect,
		}
	}
	for _, c := range []byte{'x', 'X'} {
		t[c] = fieldMeta{
			calField:                -1,
			canonicalIntervalLetter: c,
			skeletonGroup:           groupZone,
			widthEquiv:              c,
			splitNorm:               splitZoneDirect,
		}
	}

	return t
}()

func metaOf(c byte) fieldMeta {
	if c < 128 {
		return fieldMetas[c]
	}
	return fieldMeta{calField: -1}
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package builtin

import (
	"github.com/hajimehoshi/ekuma/internal/engine"
	"github.com/hajimehoshi/ekuma/internal/storage"
	"github.com/hajimehoshi/ekuma/internal/temporal"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// createPlainDate implements CreateTemporalDate.
func createPlainDate(cx *engine.ExecutionContext, d temporal.ISODate, cal string, nt *storage.Object) storage.Value {
	if !temporal.ISODateWithinLimits(d) {
		cx.ThrowRangeError("date is out of range")
	}
	proto := cx.GetPrototypeFromConstructor(nt, storage.IntrinsicTemporalPlainDatePrototype)
	return storage.ObjectValue(cx.NewTemporalObject(proto, &plainDateSlots{
		date: d,
		cal:  cal,
	}))
}

// createPlainDateTime implements CreateTemporalDateTime.
func createPlainDateTime(cx *engine.ExecutionContext, dt temporal.ISODateTime, cal string, nt *storage.Object) storage.Value {
	if !temporal.ISODateTimeWithinLimits(dt) {
		cx.ThrowRangeError("date-time is out of range")
	}
	proto := cx.GetPrototypeFromConstructor(nt, storage.IntrinsicTemporalPlainDateTimePrototype)
	return storage.ObjectValue(cx.NewTemporalObject(proto, &plainDateTimeSlots{
		dt:  dt,
		cal: cal,
	}))
}

// newPlainTime implements CreateTemporalTime.
func newPlainTime(cx *engine.ExecutionContext, t temporal.Time, nt *storage.Object) storage.Value {
	proto := cx.GetPrototypeFromConstructor(nt, storage.IntrinsicTemporalPlainTimePrototype)
	return storage.ObjectValue(cx.NewTemporalObject(proto, &plainTimeSlots{
		t: t,
	}))
}

func thisPlainDate(cx *engine.ExecutionContext, this storage.Value, name string) *plainDateSlots {
	s, ok := storage.TemporalData(this).(*plainDateSlots)
	if !ok {
		incompatible(cx, "Temporal.PlainDate.prototype."+name, this)
	}
	return s
}

func thisPlainTime(cx *engine.ExecutionContext, this storage.Value, name string) *plainTimeSlots {
	s, ok := storage.TemporalData(this).(*plainTimeSlots)
	if !ok {
		incompatible(cx, "Temporal.PlainTime.prototype."+name, this)
	}
	return s
}

func thisPlainDateTime(cx *engine.ExecutionContext, this storage.Value, name string) *plainDateTimeSlots {
	s, ok := storage.TemporalData(this).(*plainDateTimeSlots)
	if !ok {
		incompatible(cx, "Temporal.PlainDateTime.prototype."+name, this)
	}
	return s
}

// toTemporalDate implements ToTemporalDate.
func toTemporalDate(cx *engine.ExecutionContext, item, options storage.Value) plainDateSlots {
	if item.IsObject() {
		switch s := storage.TemporalData(item).(type) {
		case *plainDateSlots:
			getOverflowOption(cx, getOptionsObject(cx, options))
			return *s
		case *zonedDateTimeSlots:
			dt := s.localDateTime()
			getOverflowOption(cx, getOptionsObject(cx, options))
			return plainDateSlots{
				date: dt.Date,
				cal:  s.cal,
			}
		case *plainDateTimeSlots:
			getOverflowOption(cx, getOptionsObject(cx, options))
			return plainDateSlots{
				date: s.dt.Date,
				cal:  s.cal,
			}
		}
		o := item.Object()
		cal := calendarWithISODefault(cx, o)
		f := prepareCalendarFields(cx, cal, o, dateFieldNames, fieldsNoneRequired)
		overflow := getOverflowOption(cx, getOptionsObject(cx, options))
		d := must(temporal.CalendarDateFromFields(cal, f, overflow))
		return plainDateSlots{
			date: d,
			cal:  cal,
		}
	}
	str := requireString(cx, item, "date")
	p := must(temporal.ParseISODateTime(str, cx.Poll, temporal.GoalDateTime))
	cal := canonicalizeParsedCalendar(cx, p.Calendar)
	getOverflowOption(cx, getOptionsObject(cx, options))
	d := temporal.ISODate{Year: p.Year, Month: p.Month, Day: p.Day}
	if !temporal.ISODateWithinLimits(d) {
		cx.ThrowRangeError("date is out of range")
	}
	return plainDateSlots{
		date: d,
		cal:  cal,
	}
}

// toTemporalDateTime implements ToTemporalDateTime.
func toTemporalDateTime(cx *engine.ExecutionContext, item, options storage.Value) plainDateTimeSlots {
	if item.IsObject() {
		switch s := storage.TemporalData(item).(type) {
		case *plainDateTimeSlots:
			getOverflowOption(cx, getOptionsObject(cx, options))
			return *s
		case *zonedDateTimeSlots:
			dt := s.localDateTime()
			getOverflowOption(cx, getOptionsObject(cx, options))
			return plainDateTimeSlots{
				dt:  dt,
				cal: s.cal,
			}
		case *plainDateSlots:
			getOverflowOption(cx, getOptionsObject(cx, options))
			dt := temporal.ISODateTime{
				Date: s.date,
			}
			if !temporal.ISODateTimeWithinLimits(dt) {
				cx.ThrowRangeError("date-time is out of range")
			}
			return plainDateTimeSlots{
				dt:  dt,
				cal: s.cal,
			}
		}
		o := item.Object()
		cal := calendarWithISODefault(cx, o)
		f := prepareCalendarFields(cx, cal, o, append(append([]string{}, dateFieldNames...), timeFieldNames...), fieldsNoneRequired)
		overflow := getOverflowOption(cx, getOptionsObject(cx, options))
		dt := interpretDateTimeFields(cx, cal, f, overflow)
		if !temporal.ISODateTimeWithinLimits(dt) {
			cx.ThrowRangeError("date-time is out of range")
		}
		return plainDateTimeSlots{
			dt:  dt,
			cal: cal,
		}
	}
	str := requireString(cx, item, "date-time")
	p := must(temporal.ParseISODateTime(str, cx.Poll, temporal.GoalDateTime))
	cal := canonicalizeParsedCalendar(cx, p.Calendar)
	getOverflowOption(cx, getOptionsObject(cx, options))
	dt := temporal.ISODateTime{
		Date: temporal.ISODate{Year: p.Year, Month: p.Month, Day: p.Day},
		Time: p.Time,
	}
	if !temporal.ISODateTimeWithinLimits(dt) {
		cx.ThrowRangeError("date-time is out of range")
	}
	return plainDateTimeSlots{
		dt:  dt,
		cal: cal,
	}
}

// toTemporalTime implements ToTemporalTime.
func toTemporalTime(cx *engine.ExecutionContext, item, options storage.Value) temporal.Time {
	if item.IsObject() {
		switch s := storage.TemporalData(item).(type) {
		case *plainTimeSlots:
			getOverflowOption(cx, getOptionsObject(cx, options))
			return s.t
		case *plainDateTimeSlots:
			getOverflowOption(cx, getOptionsObject(cx, options))
			return s.dt.Time
		case *zonedDateTimeSlots:
			dt := s.localDateTime()
			getOverflowOption(cx, getOptionsObject(cx, options))
			return dt.Time
		}
		tr := toTemporalTimeRecord(cx, item.Object(), false)
		overflow := getOverflowOption(cx, getOptionsObject(cx, options))
		v := tr.values
		return must(temporal.RegulateTime(v[0], v[1], v[2], v[3], v[4], v[5], overflow))
	}
	str := requireString(cx, item, "time")
	p := must(temporal.ParseISODateTime(str, cx.Poll, temporal.GoalTime))
	getOverflowOption(cx, getOptionsObject(cx, options))
	return p.Time
}

// toTimeRecordOrMidnight implements ToTimeRecordOrMidnight.
func toTimeRecordOrMidnight(cx *engine.ExecutionContext, item storage.Value) temporal.Time {
	if item.IsUndefined() {
		return temporal.MidnightTime
	}
	return toTemporalTime(cx, item, storage.Undefined)
}

// calendarFieldNative returns the getter of the calendar field name. dateOf returns the ISO date
// and the calendar of a receiver, or throws a TypeError.
//
//go:noinline
func calendarFieldNative(name string, dateOf func(cx *engine.ExecutionContext, this storage.Value, name string) (temporal.ISODate, string)) engine.NativeFunc {
	return temporalNative(func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		d, cal := dateOf(cx, this, name)
		if name == "calendarId" {
			return cx.NewString(wtf8.String(cal))
		}
		c := temporal.CalendarISOToDate(cal, d)
		switch name {
		case "era":
			if c.Era == "" {
				return storage.Undefined
			}
			return cx.NewString(wtf8.String(c.Era))
		case "eraYear":
			if c.Era == "" {
				return storage.Undefined
			}
			return storage.Number(float64(c.EraYear))
		case "year":
			return storage.Number(float64(c.Year))
		case "month":
			return storage.Number(float64(c.Month))
		case "monthCode":
			return cx.NewString(wtf8.String(c.MonthCode))
		case "day":
			return storage.Number(float64(c.Day))
		case "dayOfWeek":
			return storage.Number(float64(c.DayOfWeek))
		case "dayOfYear":
			return storage.Number(float64(c.DayOfYear))
		case "weekOfYear":
			if c.WeekOfYear == 0 {
				return storage.Undefined
			}
			return storage.Number(float64(c.WeekOfYear))
		case "yearOfWeek":
			if c.WeekOfYear == 0 {
				return storage.Undefined
			}
			return storage.Number(float64(c.YearOfWeek))
		case "daysInWeek":
			return storage.Number(float64(c.DaysInWeek))
		case "daysInMonth":
			return storage.Number(float64(c.DaysInMonth))
		case "daysInYear":
			return storage.Number(float64(c.DaysInYear))
		case "monthsInYear":
			return storage.Number(float64(c.MonthsInYear))
		case "inLeapYear":
			return storage.Bool(c.InLeapYear)
		}
		return storage.Undefined
	})
}

// timeGetterNames are the names of the time getters.
var timeGetterNames = []string{"hour", "minute", "second", "millisecond", "microsecond", "nanosecond"}

// timeField returns the field name of t.
func timeField(t temporal.Time, name string) int {
	switch name {
	case "hour":
		return t.Hour
	case "minute":
		return t.Minute
	case "second":
		return t.Second
	case "millisecond":
		return t.Millisecond
	case "microsecond":
		return t.Microsecond
	}
	return t.Nanosecond
}

// calendarEquals implements CalendarEquals.
func calendarEquals(a, b string) bool {
	return a == b
}

// checkSameCalendar throws a RangeError when the calendars of a difference are not equal.
func checkSameCalendar(cx *engine.ExecutionContext, a, b string) {
	if !calendarEquals(a, b) {
		cx.ThrowRangeError("the calendars " + a + " and " + b + " differ")
	}
}

// toZonedDateTimeArgs reads the argument of PlainDate.prototype.toZonedDateTime.
func toZonedDateTimeArgs(cx *engine.ExecutionContext, item storage.Value) (temporal.TimeZone, storage.Value) {
	if item.IsObject() {
		o := item.Object()
		tzLike := get(cx, o, "timeZone")
		if tzLike.IsUndefined() {
			return toTimeZone(cx, item), storage.Undefined
		}
		tz := toTimeZone(cx, tzLike)
		return tz, get(cx, o, "plainTime")
	}
	return toTimeZone(cx, item), storage.Undefined
}

func initTemporalPlainDate(cx *engine.ExecutionContext, ns *storage.Object) {
	ctor, proto := temporalConstructor(cx, ns, "PlainDate", 3, storage.IntrinsicTemporalPlainDatePrototype, nativePlainDateConstructor)
	method(cx, ctor, "from", 1, nativePlainDateFrom)
	method(cx, ctor, "compare", 2, nativePlainDateCompare)

	getter(cx, proto, cx.Intern("calendarId"), "calendarId", nativePlainDateCalendarId)
	getter(cx, proto, cx.Intern("era"), "era", nativePlainDateEra)
	getter(cx, proto, cx.Intern("eraYear"), "eraYear", nativePlainDateEraYear)
	getter(cx, proto, cx.Intern("year"), "year", nativePlainDateYear)
	getter(cx, proto, cx.Intern("month"), "month", nativePlainDateMonth)
	getter(cx, proto, cx.Intern("monthCode"), "monthCode", nativePlainDateMonthCode)
	getter(cx, proto, cx.Intern("day"), "day", nativePlainDateDay)
	getter(cx, proto, cx.Intern("dayOfWeek"), "dayOfWeek", nativePlainDateDayOfWeek)
	getter(cx, proto, cx.Intern("dayOfYear"), "dayOfYear", nativePlainDateDayOfYear)
	getter(cx, proto, cx.Intern("weekOfYear"), "weekOfYear", nativePlainDateWeekOfYear)
	getter(cx, proto, cx.Intern("yearOfWeek"), "yearOfWeek", nativePlainDateYearOfWeek)
	getter(cx, proto, cx.Intern("daysInWeek"), "daysInWeek", nativePlainDateDaysInWeek)
	getter(cx, proto, cx.Intern("daysInMonth"), "daysInMonth", nativePlainDateDaysInMonth)
	getter(cx, proto, cx.Intern("daysInYear"), "daysInYear", nativePlainDateDaysInYear)
	getter(cx, proto, cx.Intern("monthsInYear"), "monthsInYear", nativePlainDateMonthsInYear)
	getter(cx, proto, cx.Intern("inLeapYear"), "inLeapYear", nativePlainDateInLeapYear)
	method(cx, proto, "toPlainYearMonth", 0, nativePlainDateToPlainYearMonth)
	method(cx, proto, "toPlainMonthDay", 0, nativePlainDateToPlainMonthDay)
	method(cx, proto, "toPlainDateTime", 0, nativePlainDateToPlainDateTime)
	method(cx, proto, "toZonedDateTime", 1, nativePlainDateToZonedDateTime)
	method(cx, proto, "with", 1, nativePlainDateWith)
	method(cx, proto, "withCalendar", 1, nativePlainDateWithCalendar)
	method(cx, proto, "add", 1, nativePlainDateAdd)
	method(cx, proto, "subtract", 1, nativePlainDateSubtract)
	method(cx, proto, "until", 1, nativePlainDateUntil)
	method(cx, proto, "since", 1, nativePlainDateSince)
	method(cx, proto, "equals", 1, nativePlainDateEquals)
	method(cx, proto, "toString", 0, nativePlainDateToString)
	method(cx, proto, "toJSON", 0, nativePlainDateToJSON)
	method(cx, proto, "toLocaleString", 0, nativePlainDateToLocaleString)
	method(cx, proto, "valueOf", 0, nativePlainDateValueOf)
}

// The native functions of Temporal.PlainDate.
var (
	nativePlainDateConstructor      = engine.RegisterNative(temporalNative(plainDateConstructor))
	nativePlainDateFrom             = engine.RegisterNative(temporalNative(plainDateFrom))
	nativePlainDateCompare          = engine.RegisterNative(temporalNative(plainDateCompare))
	nativePlainDateCalendarId       = engine.RegisterNative(calendarFieldNative("calendarId", plainDateCalendarDate))
	nativePlainDateEra              = engine.RegisterNative(calendarFieldNative("era", plainDateCalendarDate))
	nativePlainDateEraYear          = engine.RegisterNative(calendarFieldNative("eraYear", plainDateCalendarDate))
	nativePlainDateYear             = engine.RegisterNative(calendarFieldNative("year", plainDateCalendarDate))
	nativePlainDateMonth            = engine.RegisterNative(calendarFieldNative("month", plainDateCalendarDate))
	nativePlainDateMonthCode        = engine.RegisterNative(calendarFieldNative("monthCode", plainDateCalendarDate))
	nativePlainDateDay              = engine.RegisterNative(calendarFieldNative("day", plainDateCalendarDate))
	nativePlainDateDayOfWeek        = engine.RegisterNative(calendarFieldNative("dayOfWeek", plainDateCalendarDate))
	nativePlainDateDayOfYear        = engine.RegisterNative(calendarFieldNative("dayOfYear", plainDateCalendarDate))
	nativePlainDateWeekOfYear       = engine.RegisterNative(calendarFieldNative("weekOfYear", plainDateCalendarDate))
	nativePlainDateYearOfWeek       = engine.RegisterNative(calendarFieldNative("yearOfWeek", plainDateCalendarDate))
	nativePlainDateDaysInWeek       = engine.RegisterNative(calendarFieldNative("daysInWeek", plainDateCalendarDate))
	nativePlainDateDaysInMonth      = engine.RegisterNative(calendarFieldNative("daysInMonth", plainDateCalendarDate))
	nativePlainDateDaysInYear       = engine.RegisterNative(calendarFieldNative("daysInYear", plainDateCalendarDate))
	nativePlainDateMonthsInYear     = engine.RegisterNative(calendarFieldNative("monthsInYear", plainDateCalendarDate))
	nativePlainDateInLeapYear       = engine.RegisterNative(calendarFieldNative("inLeapYear", plainDateCalendarDate))
	nativePlainDateToPlainYearMonth = engine.RegisterNative(temporalNative(plainDateToPlainYearMonth))
	nativePlainDateToPlainMonthDay  = engine.RegisterNative(temporalNative(plainDateToPlainMonthDay))
	nativePlainDateToPlainDateTime  = engine.RegisterNative(temporalNative(plainDateToPlainDateTime))
	nativePlainDateToZonedDateTime  = engine.RegisterNative(temporalNative(plainDateToZonedDateTime))
	nativePlainDateWith             = engine.RegisterNative(temporalNative(plainDateWith))
	nativePlainDateWithCalendar     = engine.RegisterNative(temporalNative(plainDateWithCalendar))
	nativePlainDateAdd              = engine.RegisterNative(plainDateAddNative("add"))
	nativePlainDateSubtract         = engine.RegisterNative(plainDateAddNative("subtract"))
	nativePlainDateUntil            = engine.RegisterNative(plainDateUntilNative("until"))
	nativePlainDateSince            = engine.RegisterNative(plainDateUntilNative("since"))
	nativePlainDateEquals           = engine.RegisterNative(temporalNative(plainDateEquals))
	nativePlainDateToString         = engine.RegisterNative(temporalNative(plainDateToString))
	nativePlainDateToJSON           = engine.RegisterNative(plainDateToJSONNative("toJSON"))
	nativePlainDateToLocaleString   = engine.RegisterNative(plainDateToJSONNative("toLocaleString"))
	nativePlainDateValueOf          = engine.RegisterNative(temporalValueOfNative("PlainDate"))
)

// plainDateCalendarDate returns the ISO date and the calendar of this for the getter name.
func plainDateCalendarDate(cx *engine.ExecutionContext, this storage.Value, name string) (temporal.ISODate, string) {
	s := thisPlainDate(cx, this, name)
	return s.date, s.cal
}

// plainDateAddNative returns the method name of Temporal.PlainDate.prototype, which is add or
// subtract.
//
//go:noinline
func plainDateAddNative(name string) engine.NativeFunc {
	return temporalNative(func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		s := thisPlainDate(cx, this, name)
		d := toTemporalDuration(cx, arg(args, 0))
		if name == "subtract" {
			d = d.Negated()
		}
		dd := must(temporal.ToDateDurationRecordWithoutTime(&d))
		overflow := getOverflowOption(cx, getOptionsObject(cx, arg(args, 1)))
		return createPlainDate(cx, must(temporal.CalendarDateAdd(s.cal, s.date, dd, overflow)), s.cal, nil)
	})
}

// plainDateUntilNative returns the method name of Temporal.PlainDate.prototype, which is until or
// since.
//
//go:noinline
func plainDateUntilNative(name string) engine.NativeFunc {
	return temporalNative(func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		s := thisPlainDate(cx, this, name)
		other := toTemporalDate(cx, arg(args, 0), storage.Undefined)
		checkSameCalendar(cx, s.cal, other.cal)
		opts := getOptionsObject(cx, arg(args, 1))
		settings := getDifferenceSettings(cx, name == "since", opts, unitGroupDate, nil, temporal.UnitDay, temporal.UnitDay)
		if temporal.CompareISODate(s.date, other.date) == 0 {
			return newDuration(cx, temporal.Duration{}, nil)
		}
		dd := temporal.CalendarDateUntil(s.cal, s.date, other.date, settings.largestUnit)
		id := temporal.InternalDuration{
			Date: dd,
		}
		if settings.smallestUnit != temporal.UnitDay || settings.increment != 1 {
			from := temporal.ISODateTime{
				Date: s.date,
			}
			to := temporal.ISODateTime{
				Date: other.date,
			}
			id = must(temporal.RoundRelativeDuration(id, from.UTCEpochNanoseconds(), to.UTCEpochNanoseconds(), from, s.cal, nil,
				settings.largestUnit, settings.increment, settings.smallestUnit, settings.mode))
		}
		d := must(temporal.TemporalDurationFromInternal(id, temporal.UnitDay))
		if name == "since" {
			d = d.Negated()
		}
		return newDuration(cx, d, nil)
	})
}

// plainDateToJSONNative returns the method name of Temporal.PlainDate.prototype, which is toJSON or
// toLocaleString.
//
//go:noinline
func plainDateToJSONNative(name string) engine.NativeFunc {
	return temporalNative(func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		s := thisPlainDate(cx, this, name)
		return cx.NewString(wtf8.String(temporal.TemporalDateToString(s.date, s.cal, temporal.ShowCalendarAuto)))
	})
}

func plainDateConstructor(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	nt := newTarget(cx, "Temporal.PlainDate")
	y := toIntegerWithTruncation(cx, arg(args, 0), "year")
	m := toIntegerWithTruncation(cx, arg(args, 1), "month")
	d := toIntegerWithTruncation(cx, arg(args, 2), "day")
	cal := temporal.ISO8601
	if c := arg(args, 3); !c.IsUndefined() {
		cal = must(temporal.CanonicalizeCalendar(requireString(cx, c, "calendar")))
	}
	date := must(temporal.CreateISODateRecord(y, m, d))
	return createPlainDate(cx, date, cal, nt)
}

func plainDateFrom(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := toTemporalDate(cx, arg(args, 0), arg(args, 1))
	return createPlainDate(cx, s.date, s.cal, nil)
}

func plainDateCompare(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	one := toTemporalDate(cx, arg(args, 0), storage.Undefined)
	two := toTemporalDate(cx, arg(args, 1), storage.Undefined)
	return compareResult(temporal.CompareISODate(one.date, two.date))
}

func plainDateToPlainYearMonth(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDate(cx, this, "toPlainYearMonth")
	f := temporal.ISODateToFields(s.cal, s.date, temporal.FieldsDate)
	return createPlainYearMonth(cx, must(temporal.CalendarYearMonthFromFields(s.cal, f, temporal.OverflowConstrain)), s.cal, nil)
}

func plainDateToPlainMonthDay(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDate(cx, this, "toPlainMonthDay")
	f := temporal.ISODateToFields(s.cal, s.date, temporal.FieldsDate)
	return createPlainMonthDay(cx, must(temporal.CalendarMonthDayFromFields(s.cal, f, temporal.OverflowConstrain)), s.cal, nil)
}

func plainDateToPlainDateTime(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDate(cx, this, "toPlainDateTime")
	t := toTimeRecordOrMidnight(cx, arg(args, 0))
	return createPlainDateTime(cx, temporal.ISODateTime{
		Date: s.date,
		Time: t,
	}, s.cal, nil)
}

func plainDateToZonedDateTime(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDate(cx, this, "toZonedDateTime")
	tz, plainTime := toZonedDateTimeArgs(cx, arg(args, 0))
	var epochNs temporal.Int128
	if plainTime.IsUndefined() {
		epochNs = must(tz.StartOfDay(s.date))
	} else {
		t := toTemporalTime(cx, plainTime, storage.Undefined)
		epochNs = must(tz.EpochNanosecondsFor(temporal.ISODateTime{
			Date: s.date,
			Time: t,
		}, temporal.DisambiguationCompatible))
	}
	return newZonedDateTime(cx, epochNs, tz, s.cal, nil)
}

func plainDateWith(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDate(cx, this, "with")
	bag := rejectTemporalLikeObject(cx, arg(args, 0))
	f := temporal.ISODateToFields(s.cal, s.date, temporal.FieldsDate)
	partial := prepareCalendarFields(cx, s.cal, bag, dateFieldNames, fieldsPartial)
	f = temporal.CalendarMergeFields(s.cal, f, partial)
	overflow := getOverflowOption(cx, getOptionsObject(cx, arg(args, 1)))
	return createPlainDate(cx, must(temporal.CalendarDateFromFields(s.cal, f, overflow)), s.cal, nil)
}

func plainDateWithCalendar(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDate(cx, this, "withCalendar")
	cal := toCalendar(cx, arg(args, 0))
	return createPlainDate(cx, s.date, cal, nil)
}

func plainDateEquals(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDate(cx, this, "equals")
	other := toTemporalDate(cx, arg(args, 0), storage.Undefined)
	return storage.Bool(temporal.CompareISODate(s.date, other.date) == 0 && calendarEquals(s.cal, other.cal))
}

func plainDateToString(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDate(cx, this, "toString")
	show := getShowCalendarOption(cx, getOptionsObject(cx, arg(args, 0)))
	return cx.NewString(wtf8.String(temporal.TemporalDateToString(s.date, s.cal, show)))
}

// maximumTimeIncrements are the maximum rounding increments of the time units within a day.
var maximumTimeIncrements = map[temporal.Unit]int64{
	temporal.UnitDay:         1,
	temporal.UnitHour:        24,
	temporal.UnitMinute:      60,
	temporal.UnitSecond:      60,
	temporal.UnitMillisecond: 1000,
	temporal.UnitMicrosecond: 1000,
	temporal.UnitNanosecond:  1000,
}

// toStringRounding reads the options of the toString methods of PlainTime, PlainDateTime and
// ZonedDateTime that are common to them, after the options that come before them.
func toStringRounding(cx *engine.ExecutionContext, opts *storage.Object) (temporal.Precision, temporal.RoundingMode, temporal.Unit) {
	digits := getFractionalSecondDigitsOption(cx, opts)
	mode := getRoundingModeOption(cx, opts, temporal.RoundTrunc)
	unit := getUnitOption(cx, opts, "smallestUnit", false)
	return digits, mode, unit
}

// checkToStringUnit validates the smallestUnit of a toString method.
func checkToStringUnit(cx *engine.ExecutionContext, unit temporal.Unit) {
	validateUnit(cx, unit, unitGroupTime)
	if unit == temporal.UnitHour {
		cx.ThrowRangeError("smallestUnit must not be hour")
	}
}

// roundOptions reads the options of the round methods of PlainTime, PlainDateTime and
// ZonedDateTime. withDay allows the day unit.
func roundOptions(cx *engine.ExecutionContext, roundTo storage.Value, withDay bool) (int64, temporal.RoundingMode, temporal.Unit) {
	opts := roundToOptions(cx, roundTo, "smallestUnit")
	increment := getRoundingIncrementOption(cx, opts)
	mode := getRoundingModeOption(cx, opts, temporal.RoundHalfExpand)
	unit := getUnitOption(cx, opts, "smallestUnit", true)
	if withDay {
		validateUnit(cx, unit, unitGroupTime, temporal.UnitDay)
	} else {
		validateUnit(cx, unit, unitGroupTime)
	}
	maximum := maximumTimeIncrements[unit]
	check(temporal.ValidateTemporalRoundingIncrement(increment, maximum, maximum == 1))
	return increment, mode, unit
}

func initTemporalPlainTime(cx *engine.ExecutionContext, ns *storage.Object) {
	ctor, proto := temporalConstructor(cx, ns, "PlainTime", 0, storage.IntrinsicTemporalPlainTimePrototype, nativePlainTimeConstructor)
	method(cx, ctor, "from", 1, nativePlainTimeFrom)
	method(cx, ctor, "compare", 2, nativePlainTimeCompare)
	getter(cx, proto, cx.Intern("hour"), "hour", nativePlainTimeHour)
	getter(cx, proto, cx.Intern("minute"), "minute", nativePlainTimeMinute)
	getter(cx, proto, cx.Intern("second"), "second", nativePlainTimeSecond)
	getter(cx, proto, cx.Intern("millisecond"), "millisecond", nativePlainTimeMillisecond)
	getter(cx, proto, cx.Intern("microsecond"), "microsecond", nativePlainTimeMicrosecond)
	getter(cx, proto, cx.Intern("nanosecond"), "nanosecond", nativePlainTimeNanosecond)
	method(cx, proto, "with", 1, nativePlainTimeWith)
	method(cx, proto, "add", 1, nativePlainTimeAdd)
	method(cx, proto, "subtract", 1, nativePlainTimeSubtract)
	method(cx, proto, "until", 1, nativePlainTimeUntil)
	method(cx, proto, "since", 1, nativePlainTimeSince)
	method(cx, proto, "round", 1, nativePlainTimeRound)
	method(cx, proto, "equals", 1, nativePlainTimeEquals)
	method(cx, proto, "toString", 0, nativePlainTimeToString)
	method(cx, proto, "toJSON", 0, nativePlainTimeToJSON)
	method(cx, proto, "toLocaleString", 0, nativePlainTimeToLocaleString)
	method(cx, proto, "valueOf", 0, nativePlainTimeValueOf)
}

// The native functions of Temporal.PlainTime.
var (
	nativePlainTimeConstructor    = engine.RegisterNative(temporalNative(plainTimeConstructor))
	nativePlainTimeFrom           = engine.RegisterNative(temporalNative(plainTimeFrom))
	nativePlainTimeCompare        = engine.RegisterNative(temporalNative(plainTimeCompare))
	nativePlainTimeHour           = engine.RegisterNative(plainTimeTimeNative("hour"))
	nativePlainTimeMinute         = engine.RegisterNative(plainTimeTimeNative("minute"))
	nativePlainTimeSecond         = engine.RegisterNative(plainTimeTimeNative("second"))
	nativePlainTimeMillisecond    = engine.RegisterNative(plainTimeTimeNative("millisecond"))
	nativePlainTimeMicrosecond    = engine.RegisterNative(plainTimeTimeNative("microsecond"))
	nativePlainTimeNanosecond     = engine.RegisterNative(plainTimeTimeNative("nanosecond"))
	nativePlainTimeWith           = engine.RegisterNative(temporalNative(plainTimeWith))
	nativePlainTimeAdd            = engine.RegisterNative(plainTimeAddNative("add"))
	nativePlainTimeSubtract       = engine.RegisterNative(plainTimeAddNative("subtract"))
	nativePlainTimeUntil          = engine.RegisterNative(plainTimeUntilNative("until"))
	nativePlainTimeSince          = engine.RegisterNative(plainTimeUntilNative("since"))
	nativePlainTimeRound          = engine.RegisterNative(temporalNative(plainTimeRound))
	nativePlainTimeEquals         = engine.RegisterNative(temporalNative(plainTimeEquals))
	nativePlainTimeToString       = engine.RegisterNative(temporalNative(plainTimeToString))
	nativePlainTimeToJSON         = engine.RegisterNative(plainTimeToJSONNative("toJSON"))
	nativePlainTimeToLocaleString = engine.RegisterNative(plainTimeToJSONNative("toLocaleString"))
	nativePlainTimeValueOf        = engine.RegisterNative(temporalValueOfNative("PlainTime"))
)

// plainTimeTimeNative returns the getter of the time field name of Temporal.PlainTime.prototype.
//
//go:noinline
func plainTimeTimeNative(name string) engine.NativeFunc {
	return temporalNative(func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		return storage.Number(float64(timeField(thisPlainTime(cx, this, name).t, name)))
	})
}

// plainTimeAddNative returns the method name of Temporal.PlainTime.prototype, which is add or
// subtract.
//
//go:noinline
func plainTimeAddNative(name string) engine.NativeFunc {
	return temporalNative(func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		s := thisPlainTime(cx, this, name)
		d := toTemporalDuration(cx, arg(args, 0))
		if name == "subtract" {
			d = d.Negated()
		}
		id := temporal.ToInternalDurationRecordWith24HourDays(&d)
		t, _ := temporal.AddTime(s.t, id.Time)
		return newPlainTime(cx, t, nil)
	})
}

// plainTimeUntilNative returns the method name of Temporal.PlainTime.prototype, which is until or
// since.
//
//go:noinline
func plainTimeUntilNative(name string) engine.NativeFunc {
	return temporalNative(func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		s := thisPlainTime(cx, this, name)
		other := toTemporalTime(cx, arg(args, 0), storage.Undefined)
		opts := getOptionsObject(cx, arg(args, 1))
		settings := getDifferenceSettings(cx, name == "since", opts, unitGroupTime, nil, temporal.UnitNanosecond, temporal.UnitHour)
		t := must(temporal.RoundTimeDuration(temporal.DifferenceTime(s.t, other), settings.increment, settings.smallestUnit, settings.mode))
		d := must(temporal.TemporalDurationFromInternal(temporal.CombineDateAndTimeDuration(temporal.DateDuration{}, t), settings.largestUnit))
		if name == "since" {
			d = d.Negated()
		}
		return newDuration(cx, d, nil)
	})
}

// plainTimeToJSONNative returns the method name of Temporal.PlainTime.prototype, which is toJSON or
// toLocaleString.
//
//go:noinline
func plainTimeToJSONNative(name string) engine.NativeFunc {
	return temporalNative(func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		return cx.NewString(wtf8.String(temporal.TimeRecordToString(thisPlainTime(cx, this, name).t, temporal.PrecisionAuto)))
	})
}

func plainTimeConstructor(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	nt := newTarget(cx, "Temporal.PlainTime")
	var v [6]float64
	for i := range v {
		if a := arg(args, i); !a.IsUndefined() {
			v[i] = toIntegerWithTruncation(cx, a, timeGetterNames[i])
		}
	}
	t := must(temporal.CreateTimeRecord(v[0], v[1], v[2], v[3], v[4], v[5]))
	return newPlainTime(cx, t, nt)
}

func plainTimeFrom(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	return newPlainTime(cx, toTemporalTime(cx, arg(args, 0), arg(args, 1)), nil)
}

func plainTimeCompare(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	one := toTemporalTime(cx, arg(args, 0), storage.Undefined)
	two := toTemporalTime(cx, arg(args, 1), storage.Undefined)
	return compareResult(temporal.CompareTimeRecord(one, two))
}

func plainTimeWith(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainTime(cx, this, "with")
	bag := rejectTemporalLikeObject(cx, arg(args, 0))
	partial := toTemporalTimeRecord(cx, bag, true)
	t := s.t
	v := [6]float64{float64(t.Hour), float64(t.Minute), float64(t.Second), float64(t.Millisecond), float64(t.Microsecond), float64(t.Nanosecond)}
	for i := range v {
		if partial.has[i] {
			v[i] = partial.values[i]
		}
	}
	overflow := getOverflowOption(cx, getOptionsObject(cx, arg(args, 1)))
	return newPlainTime(cx, must(temporal.RegulateTime(v[0], v[1], v[2], v[3], v[4], v[5], overflow)), nil)
}

func plainTimeRound(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainTime(cx, this, "round")
	increment, mode, unit := roundOptions(cx, arg(args, 0), false)
	t, _ := temporal.RoundTime(s.t, increment, unit, mode)
	return newPlainTime(cx, t, nil)
}

func plainTimeEquals(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainTime(cx, this, "equals")
	return storage.Bool(temporal.CompareTimeRecord(s.t, toTemporalTime(cx, arg(args, 0), storage.Undefined)) == 0)
}

func plainTimeToString(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainTime(cx, this, "toString")
	digits, mode, unit := toStringRounding(cx, getOptionsObject(cx, arg(args, 0)))
	checkToStringUnit(cx, unit)
	p := temporal.ToSecondsStringPrecisionRecord(unit, digits)
	t, _ := temporal.RoundTime(s.t, p.Increment, p.Unit, mode)
	return cx.NewString(wtf8.String(temporal.TimeRecordToString(t, p.Precision)))
}

func initTemporalPlainDateTime(cx *engine.ExecutionContext, ns *storage.Object) {
	ctor, proto := temporalConstructor(cx, ns, "PlainDateTime", 3, storage.IntrinsicTemporalPlainDateTimePrototype, nativePlainDateTimeConstructor)
	method(cx, ctor, "from", 1, nativePlainDateTimeFrom)
	method(cx, ctor, "compare", 2, nativePlainDateTimeCompare)

	getter(cx, proto, cx.Intern("calendarId"), "calendarId", nativePlainDateTimeCalendarId)
	getter(cx, proto, cx.Intern("era"), "era", nativePlainDateTimeEra)
	getter(cx, proto, cx.Intern("eraYear"), "eraYear", nativePlainDateTimeEraYear)
	getter(cx, proto, cx.Intern("year"), "year", nativePlainDateTimeYear)
	getter(cx, proto, cx.Intern("month"), "month", nativePlainDateTimeMonth)
	getter(cx, proto, cx.Intern("monthCode"), "monthCode", nativePlainDateTimeMonthCode)
	getter(cx, proto, cx.Intern("day"), "day", nativePlainDateTimeDay)
	getter(cx, proto, cx.Intern("dayOfWeek"), "dayOfWeek", nativePlainDateTimeDayOfWeek)
	getter(cx, proto, cx.Intern("dayOfYear"), "dayOfYear", nativePlainDateTimeDayOfYear)
	getter(cx, proto, cx.Intern("weekOfYear"), "weekOfYear", nativePlainDateTimeWeekOfYear)
	getter(cx, proto, cx.Intern("yearOfWeek"), "yearOfWeek", nativePlainDateTimeYearOfWeek)
	getter(cx, proto, cx.Intern("daysInWeek"), "daysInWeek", nativePlainDateTimeDaysInWeek)
	getter(cx, proto, cx.Intern("daysInMonth"), "daysInMonth", nativePlainDateTimeDaysInMonth)
	getter(cx, proto, cx.Intern("daysInYear"), "daysInYear", nativePlainDateTimeDaysInYear)
	getter(cx, proto, cx.Intern("monthsInYear"), "monthsInYear", nativePlainDateTimeMonthsInYear)
	getter(cx, proto, cx.Intern("inLeapYear"), "inLeapYear", nativePlainDateTimeInLeapYear)
	getter(cx, proto, cx.Intern("hour"), "hour", nativePlainDateTimeHour)
	getter(cx, proto, cx.Intern("minute"), "minute", nativePlainDateTimeMinute)
	getter(cx, proto, cx.Intern("second"), "second", nativePlainDateTimeSecond)
	getter(cx, proto, cx.Intern("millisecond"), "millisecond", nativePlainDateTimeMillisecond)
	getter(cx, proto, cx.Intern("microsecond"), "microsecond", nativePlainDateTimeMicrosecond)
	getter(cx, proto, cx.Intern("nanosecond"), "nanosecond", nativePlainDateTimeNanosecond)
	method(cx, proto, "with", 1, nativePlainDateTimeWith)
	method(cx, proto, "withPlainTime", 0, nativePlainDateTimeWithPlainTime)
	method(cx, proto, "withCalendar", 1, nativePlainDateTimeWithCalendar)
	method(cx, proto, "add", 1, nativePlainDateTimeAdd)
	method(cx, proto, "subtract", 1, nativePlainDateTimeSubtract)
	method(cx, proto, "until", 1, nativePlainDateTimeUntil)
	method(cx, proto, "since", 1, nativePlainDateTimeSince)
	method(cx, proto, "round", 1, nativePlainDateTimeRound)
	method(cx, proto, "equals", 1, nativePlainDateTimeEquals)
	method(cx, proto, "toString", 0, nativePlainDateTimeToString)
	method(cx, proto, "toJSON", 0, nativePlainDateTimeToJSON)
	method(cx, proto, "toLocaleString", 0, nativePlainDateTimeToLocaleString)
	method(cx, proto, "valueOf", 0, nativePlainDateTimeValueOf)
	method(cx, proto, "toZonedDateTime", 1, nativePlainDateTimeToZonedDateTime)
	method(cx, proto, "toPlainDate", 0, nativePlainDateTimeToPlainDate)
	method(cx, proto, "toPlainTime", 0, nativePlainDateTimeToPlainTime)
}

// The native functions of Temporal.PlainDateTime.
var (
	nativePlainDateTimeConstructor     = engine.RegisterNative(temporalNative(plainDateTimeConstructor))
	nativePlainDateTimeFrom            = engine.RegisterNative(temporalNative(plainDateTimeFrom))
	nativePlainDateTimeCompare         = engine.RegisterNative(temporalNative(plainDateTimeCompare))
	nativePlainDateTimeCalendarId      = engine.RegisterNative(calendarFieldNative("calendarId", plainDateTimeCalendarDate))
	nativePlainDateTimeEra             = engine.RegisterNative(calendarFieldNative("era", plainDateTimeCalendarDate))
	nativePlainDateTimeEraYear         = engine.RegisterNative(calendarFieldNative("eraYear", plainDateTimeCalendarDate))
	nativePlainDateTimeYear            = engine.RegisterNative(calendarFieldNative("year", plainDateTimeCalendarDate))
	nativePlainDateTimeMonth           = engine.RegisterNative(calendarFieldNative("month", plainDateTimeCalendarDate))
	nativePlainDateTimeMonthCode       = engine.RegisterNative(calendarFieldNative("monthCode", plainDateTimeCalendarDate))
	nativePlainDateTimeDay             = engine.RegisterNative(calendarFieldNative("day", plainDateTimeCalendarDate))
	nativePlainDateTimeDayOfWeek       = engine.RegisterNative(calendarFieldNative("dayOfWeek", plainDateTimeCalendarDate))
	nativePlainDateTimeDayOfYear       = engine.RegisterNative(calendarFieldNative("dayOfYear", plainDateTimeCalendarDate))
	nativePlainDateTimeWeekOfYear      = engine.RegisterNative(calendarFieldNative("weekOfYear", plainDateTimeCalendarDate))
	nativePlainDateTimeYearOfWeek      = engine.RegisterNative(calendarFieldNative("yearOfWeek", plainDateTimeCalendarDate))
	nativePlainDateTimeDaysInWeek      = engine.RegisterNative(calendarFieldNative("daysInWeek", plainDateTimeCalendarDate))
	nativePlainDateTimeDaysInMonth     = engine.RegisterNative(calendarFieldNative("daysInMonth", plainDateTimeCalendarDate))
	nativePlainDateTimeDaysInYear      = engine.RegisterNative(calendarFieldNative("daysInYear", plainDateTimeCalendarDate))
	nativePlainDateTimeMonthsInYear    = engine.RegisterNative(calendarFieldNative("monthsInYear", plainDateTimeCalendarDate))
	nativePlainDateTimeInLeapYear      = engine.RegisterNative(calendarFieldNative("inLeapYear", plainDateTimeCalendarDate))
	nativePlainDateTimeHour            = engine.RegisterNative(plainDateTimeTimeNative("hour"))
	nativePlainDateTimeMinute          = engine.RegisterNative(plainDateTimeTimeNative("minute"))
	nativePlainDateTimeSecond          = engine.RegisterNative(plainDateTimeTimeNative("second"))
	nativePlainDateTimeMillisecond     = engine.RegisterNative(plainDateTimeTimeNative("millisecond"))
	nativePlainDateTimeMicrosecond     = engine.RegisterNative(plainDateTimeTimeNative("microsecond"))
	nativePlainDateTimeNanosecond      = engine.RegisterNative(plainDateTimeTimeNative("nanosecond"))
	nativePlainDateTimeWith            = engine.RegisterNative(temporalNative(plainDateTimeWith))
	nativePlainDateTimeWithPlainTime   = engine.RegisterNative(temporalNative(plainDateTimeWithPlainTime))
	nativePlainDateTimeWithCalendar    = engine.RegisterNative(temporalNative(plainDateTimeWithCalendar))
	nativePlainDateTimeAdd             = engine.RegisterNative(plainDateTimeAddNative("add"))
	nativePlainDateTimeSubtract        = engine.RegisterNative(plainDateTimeAddNative("subtract"))
	nativePlainDateTimeUntil           = engine.RegisterNative(plainDateTimeUntilNative("until"))
	nativePlainDateTimeSince           = engine.RegisterNative(plainDateTimeUntilNative("since"))
	nativePlainDateTimeRound           = engine.RegisterNative(temporalNative(plainDateTimeRound))
	nativePlainDateTimeEquals          = engine.RegisterNative(temporalNative(plainDateTimeEquals))
	nativePlainDateTimeToString        = engine.RegisterNative(temporalNative(plainDateTimeToString))
	nativePlainDateTimeToJSON          = engine.RegisterNative(plainDateTimeToJSONNative("toJSON"))
	nativePlainDateTimeToLocaleString  = engine.RegisterNative(plainDateTimeToJSONNative("toLocaleString"))
	nativePlainDateTimeValueOf         = engine.RegisterNative(temporalValueOfNative("PlainDateTime"))
	nativePlainDateTimeToZonedDateTime = engine.RegisterNative(temporalNative(plainDateTimeToZonedDateTime))
	nativePlainDateTimeToPlainDate     = engine.RegisterNative(temporalNative(plainDateTimeToPlainDate))
	nativePlainDateTimeToPlainTime     = engine.RegisterNative(temporalNative(plainDateTimeToPlainTime))
)

// plainDateTimeCalendarDate returns the ISO date and the calendar of this for the getter name.
func plainDateTimeCalendarDate(cx *engine.ExecutionContext, this storage.Value, name string) (temporal.ISODate, string) {
	s := thisPlainDateTime(cx, this, name)
	return s.dt.Date, s.cal
}

// plainDateTimeTimeNative returns the getter of the time field name of
// Temporal.PlainDateTime.prototype.
//
//go:noinline
func plainDateTimeTimeNative(name string) engine.NativeFunc {
	return temporalNative(func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		return storage.Number(float64(timeField(thisPlainDateTime(cx, this, name).dt.Time, name)))
	})
}

// plainDateTimeAddNative returns the method name of Temporal.PlainDateTime.prototype, which is add
// or subtract.
//
//go:noinline
func plainDateTimeAddNative(name string) engine.NativeFunc {
	return temporalNative(func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		s := thisPlainDateTime(cx, this, name)
		d := toTemporalDuration(cx, arg(args, 0))
		if name == "subtract" {
			d = d.Negated()
		}
		overflow := getOverflowOption(cx, getOptionsObject(cx, arg(args, 1)))
		id := temporal.ToInternalDurationRecordWith24HourDays(&d)
		t, days := temporal.AddTime(s.dt.Time, id.Time)
		dd := must(temporal.AdjustDateDurationRecord(id.Date, days, -1<<63, -1<<63))
		date := must(temporal.CalendarDateAdd(s.cal, s.dt.Date, dd, overflow))
		return createPlainDateTime(cx, temporal.ISODateTime{
			Date: date,
			Time: t,
		}, s.cal, nil)
	})
}

// plainDateTimeUntilNative returns the method name of Temporal.PlainDateTime.prototype, which is
// until or since.
//
//go:noinline
func plainDateTimeUntilNative(name string) engine.NativeFunc {
	return temporalNative(func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		s := thisPlainDateTime(cx, this, name)
		other := toTemporalDateTime(cx, arg(args, 0), storage.Undefined)
		checkSameCalendar(cx, s.cal, other.cal)
		opts := getOptionsObject(cx, arg(args, 1))
		settings := getDifferenceSettings(cx, name == "since", opts, unitGroupDateTime, nil, temporal.UnitNanosecond, temporal.UnitDay)
		if temporal.CompareISODateTime(s.dt, other.dt) == 0 {
			return newDuration(cx, temporal.Duration{}, nil)
		}
		id := must(temporal.DifferencePlainDateTimeWithRounding(s.dt, other.dt, s.cal, settings.largestUnit, settings.increment, settings.smallestUnit, settings.mode))
		d := must(temporal.TemporalDurationFromInternal(id, settings.largestUnit))
		if name == "since" {
			d = d.Negated()
		}
		return newDuration(cx, d, nil)
	})
}

// plainDateTimeToJSONNative returns the method name of Temporal.PlainDateTime.prototype, which is
// toJSON or toLocaleString.
//
//go:noinline
func plainDateTimeToJSONNative(name string) engine.NativeFunc {
	return temporalNative(func(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
		s := thisPlainDateTime(cx, this, name)
		return cx.NewString(wtf8.String(temporal.ISODateTimeToString(s.dt, s.cal, temporal.PrecisionAuto, temporal.ShowCalendarAuto)))
	})
}

func plainDateTimeConstructor(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	nt := newTarget(cx, "Temporal.PlainDateTime")
	y := toIntegerWithTruncation(cx, arg(args, 0), "year")
	m := toIntegerWithTruncation(cx, arg(args, 1), "month")
	d := toIntegerWithTruncation(cx, arg(args, 2), "day")
	var v [6]float64
	for i := range v {
		if a := arg(args, 3+i); !a.IsUndefined() {
			v[i] = toIntegerWithTruncation(cx, a, timeGetterNames[i])
		}
	}
	cal := temporal.ISO8601
	if c := arg(args, 9); !c.IsUndefined() {
		cal = must(temporal.CanonicalizeCalendar(requireString(cx, c, "calendar")))
	}
	date := must(temporal.CreateISODateRecord(y, m, d))
	t := must(temporal.CreateTimeRecord(v[0], v[1], v[2], v[3], v[4], v[5]))
	return createPlainDateTime(cx, temporal.ISODateTime{
		Date: date,
		Time: t,
	}, cal, nt)
}

func plainDateTimeFrom(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := toTemporalDateTime(cx, arg(args, 0), arg(args, 1))
	return createPlainDateTime(cx, s.dt, s.cal, nil)
}

func plainDateTimeCompare(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	one := toTemporalDateTime(cx, arg(args, 0), storage.Undefined)
	two := toTemporalDateTime(cx, arg(args, 1), storage.Undefined)
	return compareResult(temporal.CompareISODateTime(one.dt, two.dt))
}

func plainDateTimeWith(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDateTime(cx, this, "with")
	bag := rejectTemporalLikeObject(cx, arg(args, 0))
	f := temporal.ISODateToFields(s.cal, s.dt.Date, temporal.FieldsDate)
	f.SetTime(s.dt.Time)
	partial := prepareCalendarFields(cx, s.cal, bag, append(append([]string{}, dateFieldNames...), timeFieldNames...), fieldsPartial)
	f = temporal.CalendarMergeFields(s.cal, f, partial)
	overflow := getOverflowOption(cx, getOptionsObject(cx, arg(args, 1)))
	return createPlainDateTime(cx, interpretDateTimeFields(cx, s.cal, f, overflow), s.cal, nil)
}

func plainDateTimeWithPlainTime(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDateTime(cx, this, "withPlainTime")
	t := toTimeRecordOrMidnight(cx, arg(args, 0))
	return createPlainDateTime(cx, temporal.ISODateTime{
		Date: s.dt.Date,
		Time: t,
	}, s.cal, nil)
}

func plainDateTimeWithCalendar(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDateTime(cx, this, "withCalendar")
	cal := toCalendar(cx, arg(args, 0))
	return createPlainDateTime(cx, s.dt, cal, nil)
}

func plainDateTimeRound(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDateTime(cx, this, "round")
	increment, mode, unit := roundOptions(cx, arg(args, 0), true)
	if unit == temporal.UnitNanosecond && increment == 1 {
		return createPlainDateTime(cx, s.dt, s.cal, nil)
	}
	return createPlainDateTime(cx, temporal.RoundISODateTime(s.dt, increment, unit, mode), s.cal, nil)
}

func plainDateTimeEquals(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDateTime(cx, this, "equals")
	other := toTemporalDateTime(cx, arg(args, 0), storage.Undefined)
	return storage.Bool(temporal.CompareISODateTime(s.dt, other.dt) == 0 && calendarEquals(s.cal, other.cal))
}

func plainDateTimeToString(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDateTime(cx, this, "toString")
	opts := getOptionsObject(cx, arg(args, 0))
	show := getShowCalendarOption(cx, opts)
	digits, mode, unit := toStringRounding(cx, opts)
	checkToStringUnit(cx, unit)
	p := temporal.ToSecondsStringPrecisionRecord(unit, digits)
	dt := temporal.RoundISODateTime(s.dt, p.Increment, p.Unit, mode)
	if !temporal.ISODateTimeWithinLimits(dt) {
		cx.ThrowRangeError("date-time is out of range")
	}
	return cx.NewString(wtf8.String(temporal.ISODateTimeToString(dt, s.cal, p.Precision, show)))
}

func plainDateTimeToZonedDateTime(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDateTime(cx, this, "toZonedDateTime")
	tz := toTimeZone(cx, arg(args, 0))
	d := getDisambiguationOption(cx, getOptionsObject(cx, arg(args, 1)))
	epochNs := must(tz.EpochNanosecondsFor(s.dt, d))
	return newZonedDateTime(cx, epochNs, tz, s.cal, nil)
}

func plainDateTimeToPlainDate(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDateTime(cx, this, "toPlainDate")
	return createPlainDate(cx, s.dt.Date, s.cal, nil)
}

func plainDateTimeToPlainTime(cx *engine.ExecutionContext, this storage.Value, args []storage.Value) storage.Value {
	s := thisPlainDateTime(cx, this, "toPlainTime")
	return newPlainTime(cx, s.dt.Time, nil)
}

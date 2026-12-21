// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package date_test

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/intl/date"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/temporal"
)

func TestDateFormatAndRangeInvariants(t *testing.T) {
	locales := []string{"en-US", "ja-JP", "zh-CN", "ar-EG", "fa-IR", "th-TH", "cs-CZ", "de-DE", "fr-FR", "he-IL"}
	calendars := []string{"gregory", "iso8601", "japanese", "buddhist", "chinese", "hebrew", "persian", "islamic-civil"}
	compSets := []date.Components{
		{Year: "numeric", Month: "numeric", Day: "numeric"},
		{Year: "2-digit", Month: "2-digit", Day: "2-digit"},
		{Era: "short", Year: "numeric", Month: "short", Day: "numeric"},
		{Month: "long"},
		{Month: "2-digit", Day: "2-digit"},
		{Year: "numeric", Month: "long", Day: "numeric", Hour: "numeric", Minute: "numeric"},
		{Hour: "2-digit", Minute: "2-digit", Second: "2-digit", TimeZoneName: "short"},
	}
	// Includes BCE / negative years, epoch, and cross-year / cross-month pairs.
	const msPerDay = 86400000
	instants := []int64{
		-62167219200000, // 0000-01-01 (1 BC)
		-62482752000000, // -000010-01-01
		0,               // 1970-01-01
		1704067200000,   // 2024-01-01
		1710460800000,   // 2024-03-15
		1735689600000,   // 2025-01-01
	}

	for _, l := range locales {
		for _, cal := range calendars {
			nu := locale.NumberingSystemOf(locale.DataLocale(l))
			defHC, _, _ := date.HourCycles(l)
			for _, c := range compSets {
				f := date.NewFormat(l, cal, defHC, nu, c)
				fm := date.NewFormatter(f, nu, temporal.UTC)

				// Same-instant FormatRange must collapse to "shared" matching Format.
				for _, ts := range instants {
					single := fm.Format(ts, false)
					if len(single) == 0 {
						t.Fatalf("%s/%s %+v @ %d: empty Format parts", l, cal, c, ts)
					}
					rparts := fm.FormatRange(ts, ts, false)
					if len(rparts) != len(single) {
						t.Errorf("%s/%s %+v @ %d: FormatRange(t,t) len=%d, want %d", l, cal, c, ts, len(rparts), len(single))
						continue
					}
					for i := range single {
						if rparts[i].Type != single[i].Type || rparts[i].Value != single[i].Value || rparts[i].Source != "shared" {
							t.Errorf("%s/%s %+v @ %d part %d: got %+v, want shared %+v", l, cal, c, ts, i, rparts[i], single[i])
						}
					}
				}

				// Distinct-instant FormatRange must produce non-empty parts with valid sources.
				for i := 0; i+1 < len(instants); i++ {
					rparts := fm.FormatRange(instants[i], instants[i+1], false)
					if len(rparts) == 0 {
						t.Errorf("%s/%s %+v: empty FormatRange", l, cal, c)
					}
					var b strings.Builder
					for _, p := range rparts {
						if p.Source != "shared" && p.Source != "startRange" && p.Source != "endRange" {
							t.Errorf("%s/%s: invalid source %q", l, cal, p.Source)
						}
						b.WriteString(p.Value)
					}
					if b.Len() == 0 {
						t.Errorf("%s/%s %+v: FormatRange produced empty string", l, cal, c)
					}
				}
			}
		}
	}
	_ = msPerDay
}

func TestDateFormatRangeExtendsYearBeforeEra(t *testing.T) {
	// Regression test: when a day-only skeleton extends through month -> year -> era,
	// setSeparate must propagate the year-extended skeleton to calEra so cross-era ranges
	// include month, year, and era instead of falling back to day-only ("31 – 19").
	f := date.NewFormat("en-US", "gregory", "h12", "latn", date.Components{Day: "numeric"})
	fm := date.NewFormatter(f, "latn", temporal.UTC)
	parts := fm.FormatRange(-2208988800000, -8640000000000000, false)
	var b strings.Builder
	hasEra, hasYear, hasMonth, hasDay := false, false, false, false
	for _, p := range parts {
		b.WriteString(p.Value)
		switch p.Type {
		case "era":
			hasEra = true
		case "year":
			hasYear = true
		case "month":
			hasMonth = true
		case "day":
			hasDay = true
		}
	}
	if !hasEra || !hasYear || !hasMonth || !hasDay {
		t.Fatalf("FormatRange across eras with day-only skeleton got %q (parts=%+v), want era/year/month/day", b.String(), parts)
	}
}

func TestDateNegativeYearNoLeadingZeroBeforeMinus(t *testing.T) {
	// Regression invariant for 1d0ab8b: negative era years with 2-digit or padded year
	// must never emit leading zeros before the minus sign across calendars and numbering systems.
	const msYearNeg1 = -62167219200000 - 365*86400000 // ~ -000001
	const msYearNeg100 = -65322960000000              // ~ -000100
	for _, tc := range []struct {
		locale string
		cal    string
		nu     string
		ts     int64
	}{
		{"en-US", "buddhist", "latn", -80000000000000},
		{"ar-EG", "buddhist", "arab", -80000000000000},
		{"fa-IR", "persian", "arabext", -62167219200000},
		{"en-US", "iso8601", "latn", msYearNeg1},
		{"en-US", "iso8601", "latn", msYearNeg100},
	} {
		for _, yopt := range []string{"numeric", "2-digit"} {
			f := date.NewFormat(tc.locale, tc.cal, "h23", tc.nu, date.Components{Year: yopt, Month: "2-digit", Day: "2-digit"})
			fm := date.NewFormatter(f, tc.nu, temporal.UTC)
			for _, p := range fm.Format(tc.ts, false) {
				if p.Type != "year" {
					continue
				}
				if strings.HasPrefix(p.Value, "0-") || strings.HasPrefix(p.Value, "0\u2212") || strings.HasPrefix(p.Value, "٠-") {
					t.Errorf("%s/%s/%s (%s): leading zero before minus sign in year %q", tc.locale, tc.cal, tc.nu, yopt, p.Value)
				}
			}
		}
	}
}

func FuzzDatePattern(f *testing.F) {
	f.Add("en-US", "gregory", "yMMMd")
	f.Add("ja-JP", "japanese", "GyMMMd")
	f.Add("zh-CN", "chinese", "yMd")
	f.Add("fr-FR", "gregory", "yMMMMdjmm")
	f.Add("de-DE", "gregory", "EEEdMMMMyHm")
	f.Add("ar-EG", "islamic-civil", "yMMMdHms")

	locales := []string{"en-US", "ja-JP", "zh-CN", "ar-EG", "fr-FR", "de-DE", "th-TH", "cs-CZ", "he-IL"}
	cals := []string{"gregory", "iso8601", "japanese", "buddhist", "chinese", "hebrew", "persian", "islamic-civil"}

	f.Fuzz(func(t *testing.T, loc, cal, skel string) {
		if len(skel) == 0 || len(skel) > 32 {
			return
		}
		if !locale.IsAvailable(loc) {
			loc = locales[len(loc)%len(locales)]
		}
		foundCal := slices.Contains(cals, cal)
		if !foundCal {
			cal = cals[len(cal)%len(cals)]
		}
		// Keep skeleton to ASCII pattern letters so we exercise valid skeleton paths.
		var clean strings.Builder
		for i := range len(skel) {
			c := skel[i]
			if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' {
				clean.WriteByte(c)
			}
		}
		if clean.Len() == 0 {
			return
		}
		_ = date.PatternForSkeleton(loc, cal, clean.String(), false)
		_ = date.PatternForSkeleton(loc, cal, clean.String(), true)
	})
}

func verifyDateRangeSources(t *testing.T, label string, parts []date.RangePart) {
	t.Helper()
	var seenStart, leftStart, seenEnd, leftEnd bool
	for i, p := range parts {
		if !utf8.ValidString(p.Value) {
			t.Errorf("%s: part %d has invalid UTF-8 %q", label, i, p.Value)
		}
		if p.Type == "literal" && p.Value == "" {
			t.Errorf("%s: part %d is an empty literal", label, i)
		}
		if i > 0 && p.Type == "literal" && parts[i-1].Type == "literal" {
			t.Errorf("%s: adjacent literal parts at %d and %d (%q, %q)", label, i-1, i, parts[i-1].Value, p.Value)
		}
		switch p.Source {
		case "shared":
			if seenStart {
				leftStart = true
			}
			if seenEnd {
				leftEnd = true
			}
		case "startRange":
			if leftStart {
				t.Errorf("%s: non-contiguous startRange at part %d: %+v", label, i, parts)
			}
			seenStart = true
			if seenEnd {
				leftEnd = true
			}
		case "endRange":
			if leftEnd {
				t.Errorf("%s: non-contiguous endRange at part %d: %+v", label, i, parts)
			}
			seenEnd = true
			if seenStart {
				leftStart = true
			}
		default:
			t.Errorf("%s: part %d has invalid source %q", label, i, p.Source)
		}
	}
	if seenStart != seenEnd {
		t.Errorf("%s: asymmetric range sources (seenStart=%v, seenEnd=%v): %+v", label, seenStart, seenEnd, parts)
	}
}

func FuzzDateFormat(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0, 0, 1, 1, 1, 0, 0, 0, 0, 0, 0, 0, 0}, int64(1704067200000), int64(1710460800000))
	f.Add([]byte{1, 2, 1, 1, 2, 2, 3, 2, 1, 1, 1, 1, 3, 2, 0, 1}, int64(-62167219200000), int64(0))
	f.Add([]byte{3, 5, 2, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 4, 0, 0}, int64(1709942400000), int64(1710201600000)) // zone-only across DST
	f.Add([]byte{0, 0, 0, 0, 0, 0, 2, 1, 0, 0, 0, 0, 0, 0, 1, 0}, int64(1704067200000), int64(1735689600000)) // monthDayOnly across years
	f.Add([]byte{6, 7, 3, 3, 1, 1, 4, 2, 2, 2, 2, 2, 2, 5, 0, 2}, int64(-100000000000000), int64(100000000000000))

	locales := []string{"en-US", "ja-JP", "zh-CN", "ar-EG", "fa-IR", "th-TH", "cs-CZ", "de-DE", "fr-FR", "he-IL"}
	cals := []string{"gregory", "iso8601", "japanese", "buddhist", "chinese", "hebrew", "persian", "islamic-civil"}
	hourCycles := []string{"", "h11", "h12", "h23", "h24"}
	widths := []string{"", "narrow", "short", "long"}
	digits := []string{"", "numeric", "2-digit"}
	months := []string{"", "numeric", "2-digit", "narrow", "short", "long"}
	tzNames := []string{"", "short", "long", "shortOffset", "longOffset", "shortGeneric", "longGeneric"}

	zones := []temporal.TimeZone{
		temporal.UTC,
		temporal.OffsetTimeZone(330),
		temporal.OffsetTimeZone(-660),
	}
	for _, id := range []string{"America/New_York", "Asia/Tokyo", "Pacific/Apia"} {
		if z, ok := temporal.GetAvailableNamedTimeZone(id); ok {
			zones = append(zones, z)
		}
	}

	const maxMs = 8640000000000000
	clampMs := func(x int64) int64 {
		if x < -maxMs {
			return -maxMs + (x % maxMs)
		}
		if x > maxMs {
			return x % maxMs
		}
		return x
	}

	f.Fuzz(func(t *testing.T, cfg []byte, rawX, rawY int64) {
		if len(cfg) > 64 {
			return
		}
		b := func(i int) byte {
			if i < len(cfg) {
				return cfg[i]
			}
			return 0
		}

		l := locales[int(b(0))%len(locales)]
		cal := cals[int(b(1))%len(cals)]
		hc := hourCycles[int(b(2))%len(hourCycles)]
		if hc == "" {
			hc, _, _ = date.HourCycles(l)
		}
		tz := zones[int(b(3))%len(zones)]

		c := date.Components{
			Weekday:                widths[int(b(4))%len(widths)],
			Era:                    widths[int(b(5))%len(widths)],
			Year:                   digits[int(b(6))%len(digits)],
			Month:                  months[int(b(7))%len(months)],
			Day:                    digits[int(b(8))%len(digits)],
			DayPeriod:              widths[int(b(9))%len(widths)],
			Hour:                   digits[int(b(10))%len(digits)],
			Minute:                 digits[int(b(11))%len(digits)],
			Second:                 digits[int(b(12))%len(digits)],
			FractionalSecondDigits: int(b(13) % 4),
			TimeZoneName:           tzNames[int(b(14))%len(tzNames)],
		}
		// Force zone-only or monthDayOnly modes on dedicated selector values so they get dense coverage.
		monthDayOnly := false
		switch b(15) % 8 {
		case 1:
			// Pure zone-only skeleton.
			c = date.Components{
				TimeZoneName: tzNames[1+int(b(14))%(len(tzNames)-1)],
			}
		case 2:
			// PlainMonthDay mode: month and/or day only, with ForPlainMonthDay().
			c = date.Components{
				Month: months[1+int(b(7))%(len(months)-1)],
				Day:   digits[1+int(b(8))%(len(digits)-1)],
			}
			monthDayOnly = true
		}
		if c == (date.Components{}) {
			c = date.Components{Year: "numeric", Month: "numeric", Day: "numeric"}
		}

		zoneOnly := c.TimeZoneName != "" &&
			c.Weekday == "" && c.Era == "" && c.Year == "" && c.Month == "" && c.Day == "" &&
			c.DayPeriod == "" && c.Hour == "" && c.Minute == "" && c.Second == "" && c.FractionalSecondDigits == 0

		x, y := clampMs(rawX), clampMs(rawY)
		if x > y {
			x, y = y, x
		}

		nu := locale.NumberingSystemOf(locale.DataLocale(l))
		fmtObj := date.NewFormat(l, cal, hc, nu, c)
		if monthDayOnly {
			fmtObj = fmtObj.ForPlainMonthDay()
		}
		fm := date.NewFormatter(fmtObj, nu, tz)

		// 1. Single Format invariants.
		single := fm.Format(x, false)
		if len(single) == 0 {
			t.Fatalf("%s/%s %+v: empty Format", l, cal, c)
		}
		var singleBuf strings.Builder
		for i, p := range single {
			if !utf8.ValidString(p.Value) {
				t.Errorf("%s/%s: Format part %d invalid UTF-8 %q", l, cal, i, p.Value)
			}
			singleBuf.WriteString(p.Value)
		}
		if singleBuf.Len() == 0 {
			t.Errorf("%s/%s %+v: Format produced empty string", l, cal, c)
		}
		if singleBuf.Len() > 1024 {
			t.Errorf("%s/%s %+v: Format output unexpectedly large (%d bytes)", l, cal, c, singleBuf.Len())
		}

		// 2. Zone-only skeleton invariant: zone letters must not leak into time fields.
		if zoneOnly {
			if date.HasTimeFieldForTest("z") || date.HasTimeFieldForTest("zzzz") ||
				date.HasTimeFieldForTest("O") || date.HasTimeFieldForTest("OOOO") ||
				date.HasTimeFieldForTest("v") || date.HasTimeFieldForTest("vvvv") {
				t.Errorf("zone-only skeleton reported hasTimeField=true")
			}
			for _, p := range single {
				if p.Type == "hour" || p.Type == "minute" || p.Type == "second" || p.Type == "fractionalSecond" {
					t.Errorf("%s/%s zone-only %+v: leaked time part %+v", l, cal, c, p)
				}
			}
		}

		// 3. Same-instant FormatRange(x, x) must collapse to "shared" matching Format(x).
		same := fm.FormatRange(x, x, false)
		if len(same) != len(single) {
			t.Errorf("%s/%s %+v: FormatRange(x,x) len=%d, want %d", l, cal, c, len(same), len(single))
		} else {
			for i := range single {
				if same[i].Type != single[i].Type || same[i].Value != single[i].Value || same[i].Source != "shared" {
					t.Errorf("%s/%s %+v part %d: FormatRange(x,x)=%+v, want shared %+v", l, cal, c, i, same[i], single[i])
				}
			}
		}

		// 4. Distinct-instant FormatRange(x, y) structural invariants.
		rparts := fm.FormatRange(x, y, false)
		if len(rparts) == 0 {
			t.Fatalf("%s/%s %+v: empty FormatRange", l, cal, c)
		}
		verifyDateRangeSources(t, l+"/"+cal, rparts)
		var rangeBuf strings.Builder
		for _, p := range rparts {
			rangeBuf.WriteString(p.Value)
			if monthDayOnly && (p.Type == "year" || p.Type == "era") {
				t.Errorf("%s/%s monthDayOnly %+v: FormatRange leaked %q part (%+v)", l, cal, c, p.Type, rparts)
			}
		}
		if rangeBuf.Len() == 0 {
			t.Errorf("%s/%s %+v: FormatRange produced empty string", l, cal, c)
		}
		if rangeBuf.Len() > 2048 {
			t.Errorf("%s/%s %+v: FormatRange output unexpectedly large (%d bytes)", l, cal, c, rangeBuf.Len())
		}
	})
}

func BenchmarkDateFormat(b *testing.B) {
	f := date.NewFormat("en-US", "gregory", "h12", "latn", date.Components{
		Year:   "numeric",
		Month:  "long",
		Day:    "numeric",
		Hour:   "numeric",
		Minute: "numeric",
	})
	fm := date.NewFormatter(f, "latn", temporal.UTC)
	b.ReportAllocs()
	for b.Loop() {
		_ = fm.Format(1704067200000, false)
	}
}

func BenchmarkDateFormatRange(b *testing.B) {
	f := date.NewFormat("en-US", "gregory", "h12", "latn", date.Components{
		Year:   "numeric",
		Month:  "short",
		Day:    "numeric",
		Hour:   "numeric",
		Minute: "numeric",
	})
	fm := date.NewFormatter(f, "latn", temporal.UTC)
	// Warm up lazy rangeFormat initialization.
	_ = fm.FormatRange(1704067200000, 1710460800000, false)
	b.ReportAllocs()
	for b.Loop() {
		_ = fm.FormatRange(1704067200000, 1710460800000, false)
	}
}

func BenchmarkDateNewFormatAndRangeInit(b *testing.B) {
	c := date.Components{
		Year:   "numeric",
		Month:  "short",
		Day:    "numeric",
		Hour:   "numeric",
		Minute: "numeric",
	}
	b.ReportAllocs()
	for b.Loop() {
		f := date.NewFormat("en-US", "gregory", "h12", "latn", c)
		fm := date.NewFormatter(f, "latn", temporal.UTC)
		_ = fm.FormatRange(1704067200000, 1710460800000, false)
	}
}

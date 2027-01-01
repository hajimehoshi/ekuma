// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package date_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma/internal/datetime"
	"github.com/hajimehoshi/ekuma/internal/intl/date"
	"github.com/hajimehoshi/ekuma/internal/intl/locale"
	"github.com/hajimehoshi/ekuma/internal/temporal"
)

func TestPatterns(t *testing.T) {
	for _, tc := range []struct {
		locale string
		hc     string
		c      date.Components
		want   string
	}{
		{
			locale: "en-US",
			hc:     "h12",
			c: date.Components{
				Year:  "numeric",
				Month: "numeric",
				Day:   "numeric",
			},
			want: "M/d/y",
		},
		// A long month combines the date and the time with the "at time" pattern.
		{
			locale: "en-US",
			hc:     "h12",
			c: date.Components{
				Year:   "numeric",
				Month:  "long",
				Day:    "numeric",
				Hour:   "numeric",
				Minute: "numeric",
			},
			want: "MMMM d, y 'at' h:mm a",
		},
		// Fractional seconds are appended to the seconds with the decimal separator.
		{
			locale: "de",
			hc:     "h23",
			c: date.Components{
				Minute:                 "numeric",
				Second:                 "numeric",
				FractionalSecondDigits: 3,
			},
			want: "mm:ss,SSS",
		},
		{
			locale: "en",
			hc:     "h12",
			c: date.Components{
				DayPeriod: "long",
				Hour:      "numeric",
				Minute:    "numeric",
			},
			want: "h:mm BBBB",
		},
		// A 24-hour cycle drops the day period.
		{
			locale: "en",
			hc:     "h23",
			c: date.Components{
				DayPeriod: "long",
				Hour:      "numeric",
			},
			want: "HH",
		},
		{
			locale: "en",
			hc:     "h11",
			c: date.Components{
				Hour:   "numeric",
				Minute: "numeric",
			},
			want: "K:mm a",
		},
		{
			locale: "ja",
			hc:     "h11",
			c: date.Components{
				Hour:   "numeric",
				Minute: "numeric",
			},
			want: "aK:mm",
		},
		// A time zone that no pattern has is appended.
		{
			locale: "en",
			hc:     "h12",
			c: date.Components{
				Hour:         "numeric",
				TimeZoneName: "longGeneric",
			},
			want: "h a vvvv",
		},
	} {
		if got := date.NewFormat(tc.locale, "gregory", tc.hc, "", tc.c).Pattern(); got != tc.want {
			t.Errorf("%s %s %+v: got %q, want %q", tc.locale, tc.hc, tc.c, got, tc.want)
		}
	}
}

func TestStylePatterns(t *testing.T) {
	for _, tc := range []struct {
		hc                   string
		dateStyle, timeStyle string
		want                 string
	}{
		{
			hc:        "h12",
			dateStyle: "full",
			timeStyle: "short",
			want:      "EEEE, MMMM d, y 'at' h:mm a",
		},
		// An hour cycle other than that of the style makes a pattern from the skeleton.
		{
			hc:        "h23",
			timeStyle: "long",
			want:      "HH:mm:ss z",
		},
	} {
		if got := date.NewStyleFormat("en-US", "gregory", tc.hc, "", tc.dateStyle, tc.timeStyle).Pattern(); got != tc.want {
			t.Errorf("%s %s %s: got %q, want %q", tc.hc, tc.dateStyle, tc.timeStyle, got, tc.want)
		}
	}
}

func TestISO8601DateTimeStyle(t *testing.T) {
	for _, tc := range []struct {
		locale string
		want   string
	}{
		{
			locale: "fr",
			want:   "y MMMM d, EEEE 'à' HH:mm",
		},
		// Basque has a standard Gregorian separator and no atTime resource.
		{
			locale: "eu",
			want:   "y MMMM d, EEEE HH:mm",
		},
	} {
		f := date.NewStyleFormat(tc.locale, "iso8601", "h23", "", "full", "short")
		if got := f.Pattern(); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.locale, got, tc.want)
		}
	}
}

func zone(t testing.TB, id string) temporal.TimeZone {
	t.Helper()
	z, ok := temporal.GetAvailableNamedTimeZone(id)
	if !ok {
		t.Fatalf("no time zone %s", id)
	}
	return z
}

func join(parts []date.Part) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Value)
	}
	return b.String()
}

func TestTimeZoneNames(t *testing.T) {
	winter := time.Date(2024, 1, 15, 12, 0, 0, 0, time.UTC).UnixMilli()
	for _, tc := range []struct {
		locale string
		zone   string
		name   string
		want   string
	}{
		{"en-US", "America/Los_Angeles", "short", "PST"},
		{"en-US", "America/Los_Angeles", "long", "Pacific Standard Time"},
		{"en-US", "America/Los_Angeles", "shortGeneric", "PT"},
		{"en-US", "America/Los_Angeles", "longOffset", "GMT-08:00"},
		{"en-US", "Asia/Kolkata", "shortOffset", "GMT+5:30"},
		// A specific name that the locale lacks is the GMT format.
		{"en-US", "Asia/Kolkata", "short", "GMT+5:30"},
		// A generic name that the locale lacks is the name of the region of the zone.
		{"en-US", "Europe/London", "shortGeneric", "United Kingdom Time"},
		{"en-US", "UTC", "long", "Coordinated Universal Time"},
	} {
		f := date.NewFormat(tc.locale, "gregory", "h23", "latn", date.Components{TimeZoneName: tc.name})
		parts := date.NewFormatter(f, "latn", zone(t, tc.zone)).Format(winter, false)
		var got string
		for _, p := range parts {
			if p.Type == "timeZoneName" {
				got = p.Value
			}
		}
		if got != tc.want {
			t.Errorf("%s %s %s: got %q, want %q", tc.locale, tc.zone, tc.name, got, tc.want)
		}
	}
}

func TestTimeZoneNameAtInstant(t *testing.T) {
	for _, tc := range []struct {
		zone string
		at   time.Time
		name string
		want string
	}{
		{
			zone: "Africa/Casablanca",
			at:   time.Date(2020, 5, 25, 0, 0, 0, 0, time.UTC),
			name: "short",
			want: "GMT+0",
		},
		{
			// Whitehorse stayed at UTC-7 when Pacific daylight time ended.
			zone: "America/Whitehorse",
			at:   time.Date(2020, 3, 9, 0, 0, 0, 0, time.UTC),
			name: "short",
			want: "PDT",
		},
		{
			// CLDR specifies the daylight offset even on TZif builds with negative DST.
			zone: "Europe/Dublin",
			at:   time.Date(2024, 7, 1, 0, 0, 0, 0, time.UTC),
			name: "long",
			want: "Irish Standard Time",
		},
	} {
		f := date.NewFormat("en", "gregory", "h23", "latn", date.Components{
			TimeZoneName: tc.name,
		})
		got := join(date.NewFormatter(f, "latn", zone(t, tc.zone)).Format(tc.at.UnixMilli(), false))
		if got != tc.want {
			t.Errorf("%s at %s: got %q, want %q", tc.zone, tc.at, got, tc.want)
		}
	}
}

func TestFormat(t *testing.T) {
	afternoon := time.Date(2024, 1, 5, 15, 4, 5, 6e6, time.UTC).UnixMilli()
	noon := time.Date(2024, 1, 5, 12, 0, 0, 0, time.UTC).UnixMilli()
	for _, tc := range []struct {
		locale string
		nu     string
		c      date.Components
		t      int64
		want   string
	}{
		// The narrow no-break space of CLDR before the day period is a space.
		{
			locale: "en",
			nu:     "latn",
			c: date.Components{
				Hour:   "numeric",
				Minute: "2-digit",
			},
			t:    afternoon,
			want: "3:04 PM",
		},
		{
			locale: "en",
			nu:     "latn",
			c: date.Components{
				DayPeriod: "long",
				Hour:      "numeric",
			},
			t:    afternoon,
			want: "3 in the afternoon",
		},
		{
			locale: "en",
			nu:     "latn",
			c: date.Components{
				DayPeriod: "short",
				Hour:      "numeric",
				Minute:    "2-digit",
			},
			t:    noon,
			want: "12:00 noon",
		},
		{
			locale: "en-u-nu-arab",
			nu:     "arab",
			c: date.Components{
				Minute:                 "2-digit",
				Second:                 "2-digit",
				FractionalSecondDigits: 2,
			},
			t:    afternoon,
			want: "٠٤:٠٥٫٠٠",
		},
		{
			locale: "en",
			nu:     "latn",
			c: date.Components{
				Era:  "short",
				Year: "numeric",
			},
			t:    time.Date(-43, 3, 15, 0, 0, 0, 0, time.UTC).UnixMilli(),
			want: "44 BC",
		},
	} {
		f := date.NewFormat(tc.locale, "gregory", "h12", tc.nu, tc.c)
		if got := join(date.NewFormatter(f, tc.nu, temporal.UTC).Format(tc.t, false)); got != tc.want {
			t.Errorf("%s %+v: got %q, want %q", tc.locale, tc.c, got, tc.want)
		}
	}
}

func TestDangiCycle(t *testing.T) {
	for _, tc := range []struct {
		instant time.Time
		want    string
	}{
		// The cycle changes at lunar new year.
		{
			instant: time.Date(1984, time.February, 1, 12, 0, 0, 0, time.UTC),
			want:    "٧٧",
		},
		{
			instant: time.Date(1984, time.February, 2, 12, 0, 0, 0, time.UTC),
			want:    "٧٨",
		},
		{
			instant: time.Date(-2800, time.March, 4, 12, 0, 0, 0, time.UTC),
			want:    "\u061c-٢",
		},
	} {
		if got := date.FormatSkeleton("ar", "dangi", "arab", "G", temporal.UTC, tc.instant.UnixMilli()); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.instant, got, tc.want)
		}
	}
}

func TestCalendarFormat(t *testing.T) {
	day := func(y, m, d int) int64 {
		return time.Date(y, time.Month(m), d, 12, 0, 0, 0, time.UTC).UnixMilli()
	}
	ymd := date.Components{
		Year:  "numeric",
		Month: "numeric",
		Day:   "numeric",
	}
	yMMMMd := date.Components{
		Year:  "numeric",
		Month: "long",
		Day:   "numeric",
	}
	for _, tc := range []struct {
		locale string
		cal    string
		c      date.Components
		t      int64
		want   string
	}{
		// Adar of a leap year is Adar II.
		{
			locale: "en",
			cal:    "hebrew",
			c:      yMMMMd,
			t:      day(2024, 3, 15),
			want:   "5 Adar II 5784",
		},
		// A numeric Hebrew month is the ordinal month: Tamuz of a common year is 10.
		{
			locale: "ja",
			cal:    "hebrew",
			c:      ymd,
			t:      day(2023, 6, 20),
			want:   "AM5783/10/1",
		},
		{
			locale: "en",
			cal:    "chinese",
			c:      yMMMMd,
			t:      day(2023, 3, 22),
			want:   "Second Monthbis 1, 2023(gui-mao)",
		},
		{
			locale: "en",
			cal:    "chinese",
			c:      ymd,
			t:      day(2023, 3, 22),
			want:   "2bis/1/2023",
		},
		// The closest pattern for a date with an era uses an abbreviated month.
		{
			locale: "en",
			cal:    "chinese",
			c: date.Components{
				Era:   "short",
				Year:  "numeric",
				Month: "numeric",
				Day:   "numeric",
			},
			t:    day(2006, 3, 4),
			want: "Mo2 5, 2006",
		},
		{
			locale: "en",
			cal:    "japanese",
			c: date.Components{
				Era:   "short",
				Year:  "numeric",
				Month: "long",
				Day:   "numeric",
			},
			t:    day(2024, 3, 15),
			want: "March 15, 6 Reiwa",
		},
		// Before Meiji, the Japanese calendar has the eras of the Gregorian calendar.
		{
			locale: "en",
			cal:    "japanese",
			c: date.Components{
				Era:  "short",
				Year: "numeric",
			},
			t:    day(1850, 1, 1),
			want: "1850 AD",
		},
	} {
		f := date.NewFormat(tc.locale, tc.cal, "h12", "latn", tc.c)
		if got := join(date.NewFormatter(f, "latn", temporal.UTC).Format(tc.t, false)); got != tc.want {
			t.Errorf("%s %s %+v: got %q, want %q", tc.locale, tc.cal, tc.c, got, tc.want)
		}
	}
}

func TestFormatRange(t *testing.T) {
	day := func(y, m, d, h int) int64 {
		return time.Date(y, time.Month(m), d, h, 0, 0, 0, time.UTC).UnixMilli()
	}
	for _, tc := range []struct {
		locale string
		c      date.Components
		x, y   int64
		want   string
	}{
		// Only the fields that differ come from both dates.
		{
			locale: "en-US",
			c: date.Components{
				Year:  "numeric",
				Month: "short",
				Day:   "numeric",
			},
			x:    day(2019, 1, 3, 0),
			y:    day(2019, 1, 5, 0),
			want: "Jan [3] – (5), 2019",
		},
		// A time range on the same day has the date once.
		{
			locale: "en-US",
			c: date.Components{
				Year:   "numeric",
				Month:  "short",
				Day:    "numeric",
				Hour:   "numeric",
				Minute: "numeric",
			},
			x:    day(2019, 1, 3, 10),
			y:    day(2019, 1, 3, 11),
			want: "Jan 3, 2019, [10:00] – (11:00) AM",
		},
		// A date and a time without an interval format fall back to the whole pattern, era
		// included.
		{
			locale: "en-US",
			c: date.Components{
				Era:    "narrow",
				Year:   "numeric",
				Month:  "numeric",
				Day:    "numeric",
				Hour:   "numeric",
				Minute: "numeric",
				Second: "numeric",
			},
			x:    day(2025, 11, 4, 14),
			y:    day(2025, 11, 15, 14),
			want: "[11/4/2025 A, 2:00:00 PM] – (11/15/2025 A, 2:00:00 PM",
		},
		{
			locale: "pt",
			c: date.Components{
				Year: "numeric",
			},
			x:    day(2019, 1, 1, 0),
			y:    day(2020, 1, 1, 0),
			want: "[2019]\u2009–\u2009(2020",
		},
		// Dates that do not differ in the fields of the format are one date.
		{
			locale: "en-US",
			c: date.Components{
				Year:  "numeric",
				Month: "numeric",
			},
			x:    day(2019, 1, 3, 0),
			y:    day(2019, 1, 5, 0),
			want: "1/2019",
		},
	} {
		f := date.NewFormat(tc.locale, "gregory", "h12", "latn", tc.c)
		var b strings.Builder
		src := "shared"
		for _, p := range date.NewFormatter(f, "latn", temporal.UTC).FormatRange(tc.x, tc.y, false) {
			if p.Source != src {
				switch src {
				case "startRange":
					b.WriteString("]")
				case "endRange":
					b.WriteString(")")
				}
				switch p.Source {
				case "startRange":
					b.WriteString("[")
				case "endRange":
					b.WriteString("(")
				}
				src = p.Source
			}
			b.WriteString(p.Value)
		}
		if got := b.String(); got != tc.want {
			t.Errorf("%s %+v: got %q, want %q", tc.locale, tc.c, got, tc.want)
		}
	}
}

// A zoned date-time has a time zone name by default, but not with a component of its own.
func TestZonedDateTimeComponents(t *testing.T) {
	for _, tc := range []struct {
		c    date.Components
		want string
	}{
		{
			c:    date.Components{},
			want: "short",
		},
		{
			c: date.Components{
				Year: "numeric",
			},
			want: "",
		},
	} {
		got, ok := date.TemporalComponents(tc.c, date.Any, date.ZonedDateTime, date.InheritAll)
		if !ok || got.TimeZoneName != tc.want {
			t.Errorf("TemporalComponents(%+v): got %+v, %t, want the time zone name %q", tc.c, got, ok, tc.want)
		}
	}
}

func TestNegativeYearsAndMinusSign(t *testing.T) {
	day := func(y, m, d int) int64 {
		return time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC).UnixMilli()
	}
	for _, tc := range []struct {
		locale string
		cal    string
		nu     string
		c      date.Components
		t      int64
		want   string
	}{
		{
			locale: "en",
			cal:    "buddhist",
			nu:     "latn",
			c:      date.Components{Year: "2-digit"},
			t:      day(-600, 1, 1),
			want:   "-57 BE",
		},
		{
			locale: "en",
			cal:    "buddhist",
			nu:     "latn",
			c:      date.Components{Year: "2-digit"},
			t:      day(-544, 1, 1),
			want:   "-01 BE",
		},
		{
			locale: "en",
			cal:    "buddhist",
			nu:     "latn",
			c:      date.Components{Year: "2-digit"},
			t:      day(-643, 1, 1),
			want:   "-00 BE",
		},
		{
			locale: "en",
			cal:    "buddhist",
			nu:     "latn",
			c:      date.Components{Year: "2-digit"},
			t:      day(-543, 1, 1),
			want:   "00 BE",
		},
		{
			locale: "en",
			cal:    "persian",
			nu:     "latn",
			c:      date.Components{Year: "2-digit"},
			t:      day(500, 6, 1),
			want:   "-21 AP",
		},
		{
			locale: "sv",
			cal:    "buddhist",
			nu:     "latn",
			c:      date.Components{Year: "numeric"},
			t:      day(-600, 1, 1),
			want:   "−57 BE",
		},
		{
			locale: "sv",
			cal:    "buddhist",
			nu:     "latn",
			c:      date.Components{Year: "2-digit"},
			t:      day(-544, 1, 1),
			want:   "−01 BE",
		},
		{
			locale: "ar-EG",
			cal:    "buddhist",
			nu:     "arab",
			c:      date.Components{Year: "numeric"},
			t:      day(-600, 1, 1),
			want:   "\u061c-٥٧ BE",
		},
		{
			locale: "fa",
			cal:    "persian",
			nu:     "arabext",
			c:      date.Components{Year: "numeric"},
			t:      day(500, 6, 1),
			want:   "\u200e−۱۲۱",
		},
		{
			locale: "sv",
			cal:    "chinese",
			nu:     "latn",
			c:      date.Components{Year: "numeric"},
			t:      day(-500, 1, 1),
			want:   "−501(ji-hai)",
		},
	} {
		f := date.NewFormat(tc.locale, tc.cal, "h23", tc.nu, tc.c)
		if got := join(date.NewFormatter(f, tc.nu, temporal.UTC).Format(tc.t, false)); got != tc.want {
			t.Errorf("%s %s %s %+v: got %q, want %q", tc.locale, tc.cal, tc.nu, tc.c, got, tc.want)
		}
	}
	// Negative years with wider padding put leading zeros after the minus sign.
	if got, want := date.FormatSkeleton("sv", "buddhist", "latn", "yyy", temporal.UTC, day(-548, 1, 1)), "−005 BE"; got != want {
		t.Errorf("FormatSkeleton sv buddhist yyy (-5): got %q, want %q", got, want)
	}
}

func TestFormatRangeResolvedPattern(t *testing.T) {
	day := func(y, m, d int) int64 {
		return time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC).UnixMilli()
	}
	joinRange := func(parts []date.RangePart) string {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Value)
		}
		return b.String()
	}
	for _, tc := range []struct {
		locale string
		cal    string
		c      date.Components
		x, y   int64
		want   string
	}{
		{
			locale: "en-US",
			cal:    "gregory",
			c:      date.Components{Month: "2-digit"},
			x:      day(2024, 1, 5),
			y:      day(2024, 2, 9),
			want:   "01 – 02",
		},
		{
			locale: "en-US",
			cal:    "gregory",
			c:      date.Components{Month: "2-digit"},
			x:      day(2024, 1, 5),
			y:      day(2025, 3, 9),
			want:   "01 – 03",
		},
		{
			locale: "de-DE",
			cal:    "gregory",
			c:      date.Components{Month: "numeric"},
			x:      day(2024, 1, 5),
			y:      day(2024, 2, 9),
			want:   "1\u2009–\u20092",
		},
		{
			locale: "de-DE",
			cal:    "gregory",
			c:      date.Components{Month: "short"},
			x:      day(2024, 1, 5),
			y:      day(2024, 2, 9),
			want:   "Jan\u2009–\u2009Feb",
		},
		{
			locale: "fi-FI",
			cal:    "gregory",
			c:      date.Components{Month: "short"},
			x:      day(2024, 1, 5),
			y:      day(2024, 3, 9),
			want:   "tammi–maalis",
		},
		{
			locale: "cs-CZ",
			cal:    "gregory",
			c:      date.Components{Month: "long"},
			x:      day(2024, 1, 5),
			y:      day(2025, 3, 9),
			want:   "leden\u2009–\u2009březen",
		},
		{
			locale: "th-TH",
			cal:    "buddhist",
			c:      date.Components{Year: "numeric"},
			x:      day(2020, 1, 15),
			y:      day(2024, 3, 20),
			want:   "พ.ศ. 2563–2567",
		},
		{
			locale: "he-IL",
			cal:    "japanese",
			c:      date.Components{Year: "numeric"},
			x:      day(2020, 1, 15),
			y:      day(2024, 3, 20),
			want:   "Reiwa 2–6",
		},
		{
			locale: "ja-JP",
			cal:    "buddhist",
			c:      date.Components{Year: "numeric"},
			x:      day(2020, 1, 15),
			y:      day(2024, 3, 20),
			want:   "仏暦2563年～2567年",
		},
		{
			locale: "en-US",
			cal:    "japanese",
			c:      date.Components{Year: "numeric", Month: "numeric", Day: "numeric"},
			x:      day(2020, 1, 15),
			y:      day(2024, 3, 20),
			want:   "1/15/2 – 3/20/6 R",
		},
		{
			locale: "zh-CN",
			cal:    "gregory",
			c:      date.Components{Month: "long", Day: "numeric"},
			x:      day(2024, 1, 5),
			y:      day(2025, 3, 9),
			want:   "2024/1/5 – 2025/3/9",
		},
		{
			locale: "ja-JP",
			cal:    "gregory",
			c:      date.Components{Month: "narrow", Day: "numeric"},
			x:      day(2024, 1, 5),
			y:      day(2025, 3, 9),
			want:   "2024/01/05～2025/03/09",
		},
		{
			locale: "zh-CN",
			cal:    "gregory",
			c:      date.Components{Month: "narrow", Day: "numeric"},
			x:      day(2024, 1, 5),
			y:      day(2025, 3, 9),
			want:   "2024/1/5 – 2025/3/9",
		},
	} {
		f := date.NewFormat(tc.locale, tc.cal, "h23", "latn", tc.c)
		if got := joinRange(date.NewFormatter(f, "latn", temporal.UTC).FormatRange(tc.x, tc.y, false)); got != tc.want {
			t.Errorf("%s %s %+v: got %q, want %q", tc.locale, tc.cal, tc.c, got, tc.want)
		}
	}
}

func TestLocalizedGMTOffset(t *testing.T) {
	// Sub-minute historical offsets must use the locale's hourFormat separator instead of ':'.
	epoch := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	monrovia := zone(t, "Africa/Monrovia")
	for _, tc := range []struct {
		locale string
		name   string
		want   string
	}{
		{"fi", "longOffset", "UTC-00.44.30"},
		{"fi", "shortOffset", "UTC-0.44.30"},
		{"am", "longOffset", "ጂ ኤም ቲ-004430"},
		{"am", "shortOffset", "ጂ ኤም ቲ-04430"},
	} {
		f := date.NewFormat(tc.locale, "gregory", "h23", "latn", date.Components{
			Hour:         "numeric",
			TimeZoneName: tc.name,
		})
		var tz string
		for _, p := range date.NewFormatter(f, "latn", monrovia).Format(epoch, false) {
			if p.Type == "timeZoneName" {
				tz = p.Value
			}
		}
		if tz != tc.want {
			t.Errorf("%s %s -00:44:30 = %q, want %q", tc.locale, tc.name, tz, tc.want)
		}
	}
}

func TestZeroOffsetTimeZoneNames(t *testing.T) {
	epoch := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	tzZero := temporal.OffsetTimeZone(0)
	tzPlus0530 := temporal.OffsetTimeZone(5*60 + 30)
	for _, tc := range []struct {
		locale string
		tz     temporal.TimeZone
		name   string
		want   string
	}{
		{"en-US", tzZero, "short", "GMT"},
		{"en-US", tzZero, "long", "Greenwich Mean Time"},
		{"en-US", tzZero, "shortOffset", "GMT+0"},
		{"en-US", tzZero, "longOffset", "GMT+00:00"},
		{"en-US", tzZero, "shortGeneric", "GMT"},
		{"en-US", tzZero, "longGeneric", "Greenwich Mean Time"},
		{"ja-JP", tzZero, "short", "GMT+0"},
		{"ja-JP", tzZero, "long", "グリニッジ標準時"},
		{"ja-JP", tzZero, "shortOffset", "GMT+0"},
		{"ja-JP", tzZero, "longOffset", "GMT+00:00"},
		{"ja-JP", tzZero, "shortGeneric", "GMT+0"},
		{"ja-JP", tzZero, "longGeneric", "グリニッジ標準時"},
		{"en-US", tzPlus0530, "short", "GMT+5:30"},
		{"en-US", tzPlus0530, "long", "GMT+05:30"},
		{"en-US", tzPlus0530, "shortOffset", "GMT+5:30"},
		{"en-US", tzPlus0530, "longOffset", "GMT+05:30"},
		{"en-US", tzPlus0530, "shortGeneric", "GMT+5:30"},
		{"en-US", tzPlus0530, "longGeneric", "GMT+05:30"},
	} {
		f := date.NewFormat(tc.locale, "gregory", "h23", "latn", date.Components{
			Year:         "numeric",
			Month:        "numeric",
			Day:          "numeric",
			TimeZoneName: tc.name,
		})
		var tz string
		for _, p := range date.NewFormatter(f, "latn", tc.tz).Format(epoch, false) {
			if p.Type == "timeZoneName" {
				tz = p.Value
			}
		}
		if tz != tc.want {
			t.Errorf("%s %s %s = %q, want %q", tc.locale, tc.tz.ID(), tc.name, tz, tc.want)
		}
	}
}

func TestJapanesePreMeijiYear(t *testing.T) {
	day := func(y, m, d int) int64 {
		return time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC).UnixMilli()
	}
	f := date.NewStyleFormat("ja-JP", "japanese", "h23", "latn", "long", "")
	fm := date.NewFormatter(f, "latn", temporal.UTC)
	for _, tc := range []struct {
		t        int64
		wantFull string
		wantYear string
	}{
		{day(1, 6, 15), "西暦1年6月15日", "1"},
		{day(0, 6, 15), "紀元前1年6月15日", "1"},
		{day(2019, 6, 15), "令和元年6月15日", "元"},
	} {
		parts := fm.Format(tc.t, false)
		var full strings.Builder
		var year string
		for _, p := range parts {
			full.WriteString(p.Value)
			if p.Type == "year" {
				year = p.Value
			}
		}
		if got := full.String(); got != tc.wantFull {
			t.Errorf("t=%d full: got %q, want %q", tc.t, got, tc.wantFull)
		}
		if year != tc.wantYear {
			t.Errorf("t=%d year: got %q, want %q", tc.t, year, tc.wantYear)
		}
	}
}

func TestFormatRangeMixedFieldLetters(t *testing.T) {
	day := func(y, m, d int) int64 {
		return time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC).UnixMilli()
	}
	joinRange := func(parts []date.RangePart) string {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Value)
		}
		return b.String()
	}
	findSources := func(parts []date.RangePart, typ string) []string {
		var out []string
		for _, p := range parts {
			if p.Type == typ {
				out = append(out, p.Source)
			}
		}
		return out
	}

	// Persian / Gregorian / Islamic "fa" interval patterns mix stand-alone L and format M.
	for _, tc := range []struct {
		name      string
		locale    string
		cal       string
		nu        string
		c         date.Components
		x, y      int64
		want      string
		wantMonth []string
	}{
		{
			name:      "fa-IR persian yMMMM",
			locale:    "fa-IR",
			cal:       "persian",
			nu:        "arabext",
			c:         date.Components{Year: "numeric", Month: "long"},
			x:         day(2024, 3, 20),
			y:         day(2024, 5, 21),
			want:      "فروردین تا خرداد ۱۴۰۳",
			wantMonth: []string{"startRange", "endRange"},
		},
		{
			name:      "fa-IR persian yMMM",
			locale:    "fa-IR",
			cal:       "persian",
			nu:        "arabext",
			c:         date.Components{Year: "numeric", Month: "short"},
			x:         day(2024, 3, 20),
			y:         day(2024, 5, 21),
			want:      "فروردین تا خرداد ۱۴۰۳",
			wantMonth: []string{"startRange", "endRange"},
		},
		{
			name:      "fa-IR persian yMMMd",
			locale:    "fa-IR",
			cal:       "persian",
			nu:        "arabext",
			c:         date.Components{Year: "numeric", Month: "short", Day: "numeric"},
			x:         day(2024, 3, 20),
			y:         day(2024, 5, 25),
			want:      "۱ فروردین تا ۵ خرداد ۱۴۰۳",
			wantMonth: []string{"startRange", "endRange"},
		},
		{
			name:      "fa gregory yMMMM",
			locale:    "fa",
			cal:       "gregory",
			nu:        "arabext",
			c:         date.Components{Year: "numeric", Month: "long"},
			x:         day(2024, 1, 10),
			y:         day(2024, 3, 15),
			want:      "ژانویه تا مارس ۲۰۲۴",
			wantMonth: []string{"startRange", "endRange"},
		},
		{
			name:      "fa islamic-civil yMMMM",
			locale:    "fa",
			cal:       "islamic-civil",
			nu:        "arabext",
			c:         date.Components{Year: "numeric", Month: "long"},
			x:         day(2024, 1, 10),
			y:         day(2024, 3, 15),
			want:      "جمادی\u200cالثانی تا رمضان ۱۴۴۵ ه‍.ق.",
			wantMonth: []string{"startRange", "endRange"},
		},
	} {
		f := date.NewFormat(tc.locale, tc.cal, "h23", tc.nu, tc.c)
		parts := date.NewFormatter(f, tc.nu, temporal.UTC).FormatRange(tc.x, tc.y, false)
		if got := joinRange(parts); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		if got := findSources(parts, "month"); !slices.Equal(got, tc.wantMonth) {
			t.Errorf("%s month sources: got %v, want %v (parts=%+v)", tc.name, got, tc.wantMonth, parts)
		}
	}

	// generic[kek] IMMMEd/d = "e, d MMM - E,d MMM" mixes numeric local weekday 'e' and 'E'.
	// 2024-01-01 is Monday, 2024-01-04 is Thursday.
	mon := day(2024, 1, 1)
	thu := day(2024, 1, 4)
	for _, tc := range []struct {
		locale string
		want   string
	}{
		{
			locale: "kek-u-ca-buddhist",
			want:   "2, 1 Xbʼeen Po - ROʼ,4 Xbʼeen Po",
		},
		{
			locale: "kek-u-ca-buddhist-fw-mon",
			want:   "1, 1 Xbʼeen Po - ROʼ,4 Xbʼeen Po",
		},
		{
			locale: "kek-DE-u-ca-buddhist",
			want:   "1, 1 Xbʼeen Po - ROʼ,4 Xbʼeen Po",
		},
	} {
		f := date.NewFormat(tc.locale, "buddhist", "h23", "latn", date.Components{
			Weekday: "short",
			Month:   "short",
			Day:     "numeric",
		})
		parts := date.NewFormatter(f, "latn", temporal.UTC).FormatRange(mon, thu, false)
		if got := joinRange(parts); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.locale, got, tc.want)
		}
		if got, want := findSources(parts, "weekday"), []string{"startRange", "endRange"}; !slices.Equal(got, want) {
			t.Errorf("%s weekday sources: got %v, want %v", tc.locale, got, want)
		}
	}
}

func TestNumericLocalWeekdayFirstDay(t *testing.T) {
	// 2024-01-01 is Monday (lt.weekday = 1).
	mon := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	for _, tc := range []struct {
		locale   string
		skeleton string
		want     string
	}{
		{
			locale:   "en-US",
			skeleton: "e",
			want:     "2",
		},
		{
			locale:   "en-US",
			skeleton: "ee",
			want:     "02",
		},
		{
			locale:   "de-DE",
			skeleton: "e",
			want:     "1",
		},
		{
			locale:   "de-DE",
			skeleton: "ee",
			want:     "01",
		},
		{
			locale:   "en-US-u-fw-mon",
			skeleton: "e",
			want:     "1",
		},
		{
			locale:   "ar-EG",
			skeleton: "e",
			want:     "3",
		},
		{
			locale:   "de-DE",
			skeleton: "c",
			want:     "1",
		},
		{
			locale:   "de-DE",
			skeleton: "cc",
			want:     "1",
		},
	} {
		if got := date.FormatPattern(tc.locale, "gregory", "latn", tc.skeleton, temporal.UTC, mon); got != tc.want {
			t.Errorf("FormatPattern(%q, %q): got %q, want %q", tc.locale, tc.skeleton, got, tc.want)
		}
	}
}

func BenchmarkDateNewFormatterAndZoneName(b *testing.B) {
	epoch := time.Date(2024, 7, 1, 12, 0, 0, 0, time.UTC).UnixMilli()
	ny := zone(b, "America/New_York")
	fNoB := date.NewFormat("en-US", "gregory", "h12", "latn", date.Components{
		Year:  "numeric",
		Month: "long",
		Day:   "numeric",
	})
	b.Run("NewFormatterNoDayPeriod", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			fm := date.NewFormatter(fNoB, "latn", ny)
			if len(fm.Format(epoch, false)) == 0 {
				b.Fatal("empty")
			}
		}
	})
	b.Run("FormatTimeZoneName", func(b *testing.B) {
		fTZ := date.NewFormat("en-US", "gregory", "h23", "latn", date.Components{
			Hour:         "numeric",
			TimeZoneName: "long",
		})
		fm := date.NewFormatter(fTZ, "latn", ny)
		b.ReportAllocs()
		for b.Loop() {
			if len(fm.Format(epoch, false)) == 0 {
				b.Fatal("empty")
			}
		}
	})
}

func TestDateTimeZoneNameSubMinuteOffset(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("no time zone database: %v", err)
	}
	tz := datetime.LocationZone(loc)
	// In 1800, America/New_York observed local mean time (-04:56:02 = -17762000 ms).
	instant := time.Date(1800, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	exactOff, _ := tz.Offset(float64(instant))
	if exactOff != -17762000 {
		t.Skipf("unexpected historical offset %v ms for America/New_York", exactOff)
	}

	l := locale.DataLocale("en-US")
	exactMs, ok := datetime.NewExactOffsetMs(-17762000)
	if !ok {
		t.Fatal("NewExactOffsetMs(-17762000) failed")
	}
	if got := date.DateTimeZoneName(l, tz, instant, exactMs); got != "Eastern Standard Time" {
		t.Errorf("DateTimeZoneName with exact offset = %q, want %q", got, "Eastern Standard Time")
	}
	// Truncating to whole minutes (-04:56:00 = -17760000 ms) must not match.
	truncMs, ok := datetime.NewExactOffsetMs(-17760000)
	if !ok {
		t.Fatal("NewExactOffsetMs(-17760000) failed")
	}
	if got := date.DateTimeZoneName(l, tz, instant, truncMs); got != "" {
		t.Errorf("DateTimeZoneName with truncated offset = %q, want empty", got)
	}
}

func TestCustomLocationDSTMismatch(t *testing.T) {
	if _, err := time.LoadLocation("America/New_York"); err != nil {
		t.Skipf("no time zone database: %v", err)
	}
	joinParts := func(parts []date.Part) string {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Value)
		}
		return b.String()
	}

	summer := time.Date(2024, 7, 1, 12, 0, 0, 0, time.UTC).UnixMilli()
	winter := time.Date(2024, 1, 15, 12, 0, 0, 0, time.UTC).UnixMilli()

	fixedEDT := datetime.LocationZone(time.FixedZone("America/New_York", -4*3600))
	tzEDT, ok := temporal.SystemTimeZone(fixedEDT)
	if !ok {
		t.Fatal("SystemTimeZone(FixedZone -4h) failed")
	}

	for _, tc := range []struct {
		name  string
		epoch int64
		style string
		want  string
	}{
		{
			name:  "summer short",
			epoch: summer,
			style: "short",
			want:  "GMT-4",
		},
		{
			name:  "summer long",
			epoch: summer,
			style: "long",
			want:  "GMT-04:00",
		},
		{
			name:  "summer shortGeneric",
			epoch: summer,
			style: "shortGeneric",
			want:  "GMT-4",
		},
		{
			name:  "summer longGeneric",
			epoch: summer,
			style: "longGeneric",
			want:  "GMT-04:00",
		},
		{
			name:  "winter short",
			epoch: winter,
			style: "short",
			want:  "GMT-4",
		},
		{
			name:  "winter long",
			epoch: winter,
			style: "long",
			want:  "GMT-04:00",
		},
		{
			name:  "winter shortGeneric",
			epoch: winter,
			style: "shortGeneric",
			want:  "GMT-4",
		},
		{
			name:  "winter longGeneric",
			epoch: winter,
			style: "longGeneric",
			want:  "GMT-04:00",
		},
	} {
		f := date.NewFormat("en-US", "gregory", "h12", "latn", date.Components{
			TimeZoneName: tc.style,
		})
		fm := date.NewFormatter(f, "latn", tzEDT)
		if got := joinParts(fm.Format(tc.epoch, false)); got != tc.want {
			t.Errorf("FixedZone(-4h) %s: got %q, want %q", tc.name, got, tc.want)
		}
	}

	// DateTimeZoneName must also reject the DST-mismatched FixedZone in summer and winter.
	l := locale.DataLocale("en-US")
	off4, ok := datetime.NewExactOffsetMs(-4 * 3600 * 1000)
	if !ok {
		t.Fatal("NewExactOffsetMs(-4h) failed")
	}
	if got := date.DateTimeZoneName(l, fixedEDT, summer, off4); got != "" {
		t.Errorf("DateTimeZoneName(FixedZone -4h, summer) = %q, want empty", got)
	}
	if got := date.DateTimeZoneName(l, fixedEDT, winter, off4); got != "" {
		t.Errorf("DateTimeZoneName(FixedZone -4h, winter) = %q, want empty", got)
	}

	// FixedZone(-5h) matches winter offset and isDST=false, but lacks nearby DST transitions,
	// so generic non-location formatting must fall back to GMT offset rather than "EST".
	fixedEST := datetime.LocationZone(time.FixedZone("America/New_York", -5*3600))
	tzEST, ok := temporal.SystemTimeZone(fixedEST)
	if !ok {
		t.Fatal("SystemTimeZone(FixedZone -5h) failed")
	}
	for _, tc := range []struct {
		style string
		want  string
	}{
		{
			style: "shortGeneric",
			want:  "GMT-5",
		},
		{
			style: "longGeneric",
			want:  "GMT-05:00",
		},
	} {
		f := date.NewFormat("en-US", "gregory", "h12", "latn", date.Components{
			TimeZoneName: tc.style,
		})
		fm := date.NewFormatter(f, "latn", tzEST)
		if got := joinParts(fm.Format(winter, false)); got != tc.want {
			t.Errorf("FixedZone(-5h) winter %s: got %q, want %q", tc.style, got, tc.want)
		}
	}

	// America/Vancouver has explicit standard/daylight offsets in cldr.MetaZoneUsages;
	// raw IsDST must still reject a FixedZone whose offset happens to match summer PDT.
	fixedVancouver := datetime.LocationZone(time.FixedZone("America/Vancouver", -7*3600))
	tzVancouver, ok := temporal.SystemTimeZone(fixedVancouver)
	if !ok {
		t.Fatal("SystemTimeZone(FixedZone America/Vancouver -7h) failed")
	}
	for _, tc := range []struct {
		style string
		want  string
	}{
		{
			style: "short",
			want:  "GMT-7",
		},
		{
			style: "long",
			want:  "GMT-07:00",
		},
		{
			style: "shortGeneric",
			want:  "GMT-7",
		},
		{
			style: "longGeneric",
			want:  "GMT-07:00",
		},
	} {
		f := date.NewFormat("en-US", "gregory", "h12", "latn", date.Components{
			TimeZoneName: tc.style,
		})
		fm := date.NewFormatter(f, "latn", tzVancouver)
		if got := joinParts(fm.Format(summer, false)); got != tc.want {
			t.Errorf("FixedZone(America/Vancouver -7h) summer %s: got %q, want %q", tc.style, got, tc.want)
		}
	}
	off7, ok := datetime.NewExactOffsetMs(-7 * 3600 * 1000)
	if !ok {
		t.Fatal("NewExactOffsetMs(-7h) failed")
	}
	if got := date.DateTimeZoneName(l, fixedVancouver, summer, off7); got != "" {
		t.Errorf("DateTimeZoneName(FixedZone America/Vancouver -7h, summer) = %q, want empty", got)
	}

	// Canonical Europe/Dublin (negative DST) must continue to format via metazone offsets.
	if dublinLoc, err := time.LoadLocation("Europe/Dublin"); err == nil {
		dublinDZ := datetime.LocationZone(dublinLoc)
		dublinTZ, ok := temporal.SystemTimeZone(dublinDZ)
		if !ok {
			t.Fatal("SystemTimeZone(Europe/Dublin) failed")
		}
		fLong := date.NewFormat("en-US", "gregory", "h12", "latn", date.Components{
			TimeZoneName: "long",
		})
		fmDublin := date.NewFormatter(fLong, "latn", dublinTZ)
		if got, want := joinParts(fmDublin.Format(summer, false)), "Irish Standard Time"; got != want {
			t.Errorf("Europe/Dublin summer long: got %q, want %q", got, want)
		}
		if got, want := joinParts(fmDublin.Format(winter, false)), "Greenwich Mean Time"; got != want {
			t.Errorf("Europe/Dublin winter long: got %q, want %q", got, want)
		}
		offPlus1, ok := datetime.NewExactOffsetMs(3600 * 1000)
		if !ok {
			t.Fatal("NewExactOffsetMs(+1h) failed")
		}
		off0, ok := datetime.NewExactOffsetMs(0)
		if !ok {
			t.Fatal("NewExactOffsetMs(0) failed")
		}
		if got, want := date.DateTimeZoneName(l, dublinDZ, summer, offPlus1), "Irish Standard Time"; got != want {
			t.Errorf("DateTimeZoneName(Europe/Dublin, summer) = %q, want %q", got, want)
		}
		if got, want := date.DateTimeZoneName(l, dublinDZ, winter, off0), "Greenwich Mean Time"; got != want {
			t.Errorf("DateTimeZoneName(Europe/Dublin, winter) = %q, want %q", got, want)
		}
	}
}

func TestFormatRangeDateOnlyTimeZoneNameDST(t *testing.T) {
	joinRange := func(parts []date.RangePart) string {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Value)
		}
		return b.String()
	}
	ny := zone(t, "America/New_York")
	d1 := time.Date(2024, 11, 3, 5, 30, 0, 0, time.UTC).UnixMilli() // 1:30 AM EDT
	d2 := time.Date(2024, 11, 3, 6, 30, 0, 0, time.UTC).UnixMilli() // 1:30 AM EST
	d3 := time.Date(2024, 11, 4, 6, 30, 0, 0, time.UTC).UnixMilli() // next day EST

	dateOnly := date.NewFormat("en-US", "gregory", "h12", "latn", date.Components{
		Year:         "numeric",
		Month:        "numeric",
		Day:          "numeric",
		TimeZoneName: "short",
	})
	fmDateOnly := date.NewFormatter(dateOnly, "latn", ny)

	for _, tc := range []struct {
		name string
		x, y int64
		want string
	}{
		{
			name: "same-day DST fall-back",
			x:    d1,
			y:    d2,
			want: "11/3/2024, EDT – 11/3/2024, EST",
		},
		{
			name: "different-day across DST fall-back",
			x:    d1,
			y:    d3,
			want: "11/3/2024, EDT – 11/4/2024, EST",
		},
	} {
		parts := fmDateOnly.FormatRange(tc.x, tc.y, false)
		if got := joinRange(parts); got != tc.want {
			t.Errorf("%s: FormatRange = %q, want %q", tc.name, got, tc.want)
		}
		var startBuf, sharedBuf, endBuf strings.Builder
		for _, p := range parts {
			switch p.Source {
			case "startRange":
				startBuf.WriteString(p.Value)
			case "shared":
				sharedBuf.WriteString(p.Value)
			case "endRange":
				endBuf.WriteString(p.Value)
			default:
				t.Errorf("%s: unexpected part source %q", tc.name, p.Source)
			}
		}
		wantStart, wantEnd, _ := strings.Cut(tc.want, " – ")
		if got := startBuf.String(); got != wantStart {
			t.Errorf("%s: startRange = %q, want %q", tc.name, got, wantStart)
		}
		if got := sharedBuf.String(); got != " – " {
			t.Errorf("%s: shared = %q, want %q", tc.name, got, " – ")
		}
		if got := endBuf.String(); got != wantEnd {
			t.Errorf("%s: endRange = %q, want %q", tc.name, got, wantEnd)
		}
	}

	// With an actual time field, same-day DST fall-back still shares the date once.
	dateTime := date.NewFormat("en-US", "gregory", "h12", "latn", date.Components{
		Year:         "numeric",
		Month:        "numeric",
		Day:          "numeric",
		Hour:         "numeric",
		Minute:       "2-digit",
		TimeZoneName: "short",
	})
	fmDateTime := date.NewFormatter(dateTime, "latn", ny)
	parts := fmDateTime.FormatRange(d1, d2, false)
	if got, want := joinRange(parts), "11/3/2024, 1:30 AM EDT – 1:30 AM EST"; got != want {
		t.Errorf("date+time same-day DST fall-back = %q, want %q", got, want)
	}
}

func TestFormatRangeZoneOnlySkeleton(t *testing.T) {
	joinRange := func(parts []date.RangePart) string {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Value)
		}
		return b.String()
	}
	ny := zone(t, "America/New_York")
	d1 := time.Date(2024, 11, 3, 5, 30, 0, 0, time.UTC).UnixMilli() // 2024-11-03 01:30 EDT
	d2 := time.Date(2024, 11, 3, 6, 30, 0, 0, time.UTC).UnixMilli() // 2024-11-03 01:30 EST
	d3 := time.Date(2024, 11, 4, 6, 30, 0, 0, time.UTC).UnixMilli() // 2024-11-04 01:30 EST

	f := date.NewFormat("en-US", "gregory", "h12", "latn", date.Components{
		TimeZoneName: "short",
	})
	fm := date.NewFormatter(f, "latn", ny)

	for _, tc := range []struct {
		name string
		x, y int64
		want string
	}{
		{
			name: "same-day DST fall-back",
			x:    d1,
			y:    d2,
			want: "EDT – EST",
		},
		{
			name: "different-day across DST fall-back",
			x:    d1,
			y:    d3,
			want: "11/3/2024, EDT – 11/4/2024, EST",
		},
	} {
		if got := joinRange(fm.FormatRange(tc.x, tc.y, false)); got != tc.want {
			t.Errorf("%s: FormatRange = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestStyleNumbersOverrides(t *testing.T) {
	join := func(parts []date.Part) string {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Value)
		}
		return b.String()
	}
	d := time.Date(2025, 2, 26, 12, 34, 0, 0, time.UTC).UnixMilli() // Chinese 2025-01-29

	for _, tc := range []struct {
		name      string
		locale    string
		cal       string
		hc        string
		nu        string
		dateStyle string
		timeStyle string
		want      string
	}{
		{
			name:      "ja chinese long hanidec",
			locale:    "ja",
			cal:       "chinese",
			hc:        "h23",
			nu:        "latn",
			dateStyle: "long",
			want:      "乙巳年正月二九日",
		},
		{
			name:      "ja chinese long+short keeps time numbering system",
			locale:    "ja",
			cal:       "chinese",
			hc:        "h23",
			nu:        "arab",
			dateStyle: "long",
			timeStyle: "short",
			want:      "乙巳年正月二九日 ١٢:٣٤",
		},
		{
			name:      "zh-Hans-HK chinese long hanidec",
			locale:    "zh-Hans-HK",
			cal:       "chinese",
			hc:        "h12",
			nu:        "latn",
			dateStyle: "long",
			want:      "乙巳年正月二九日",
		},
		{
			name:      "zh chinese long retains d=hanidays",
			locale:    "zh",
			cal:       "chinese",
			hc:        "h23",
			nu:        "latn",
			dateStyle: "long",
			want:      "2025乙巳年正月廿九",
		},
		{
			name:      "haw short M=romanlow with arab nu",
			locale:    "haw",
			cal:       "gregory",
			hc:        "h12",
			nu:        "arab",
			dateStyle: "short",
			want:      "٢٦/ii/٢٥",
		},
	} {
		f := date.NewStyleFormat(tc.locale, tc.cal, tc.hc, tc.nu, tc.dateStyle, tc.timeStyle)
		fm := date.NewFormatter(f, tc.nu, temporal.UTC)
		if got := join(fm.Format(d, false)); got != tc.want {
			t.Errorf("%s: Format = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAppendFractionalSecondFallbackName(t *testing.T) {
	f := date.NewFormat("en-US", "gregory", "h12", "latn", date.Components{
		Hour:                   "numeric",
		FractionalSecondDigits: 3,
		TimeZoneName:           "short",
	})
	fm := date.NewFormatter(f, "latn", temporal.UTC)
	ts := time.Date(1970, 1, 1, 0, 0, 0, 789e6, time.UTC).UnixMilli()
	got := join(fm.Format(ts, false))
	want := "12 AM UTC ├F14: 789┤"
	if got != want {
		t.Errorf("Format = %q, want %q", got, want)
	}
}

func BenchmarkDateFormatGMT(b *testing.B) {
	epoch := time.Date(2024, 7, 1, 12, 0, 0, 0, time.UTC).UnixMilli()
	ny := zone(b, "America/New_York")
	for _, style := range []string{"longOffset", "shortOffset"} {
		b.Run(style, func(b *testing.B) {
			fTZ := date.NewFormat("en-US", "gregory", "h23", "latn", date.Components{
				Hour:         "numeric",
				TimeZoneName: style,
			})
			fm := date.NewFormatter(fTZ, "latn", ny)
			b.ReportAllocs()
			for b.Loop() {
				if len(fm.Format(epoch, false)) == 0 {
					b.Fatal("empty")
				}
			}
		})
	}
}

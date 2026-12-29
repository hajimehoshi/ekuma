// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package datetime_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma/internal/datetime"
	"github.com/hajimehoshi/ekuma/internal/poll"
)

func TestParseFormattedRoundTrip(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, loc := range []*time.Location{time.UTC, time.FixedZone("Test", 19800), loc} {
		zone := datetime.LocationZone(loc)
		values := []float64{-8.64e15, 8.64e15, -62198755200000, -62167219200000, 253402300800000, 1615705199000, 1615705200000, 1636264799000, 1636264800000}
		// A month at a time with changing weekdays and times of day.
		for month := time.January; month <= time.December; month++ {
			values = append(values, float64(time.Date(2020, month, int(month), int(month), 34, 56, 0, time.UTC).UnixMilli()))
		}
		for _, tv := range values {
			offset, name := zone.Offset(tv)
			strs := []string{datetime.UTCString(tv)}
			// The string of a local time shows the offset in whole minutes.
			if math.Mod(offset, 60000) == 0 {
				strs = append(strs, datetime.String(nil, tv, offset, name))
			}
			for _, s := range strs {
				if got := datetime.Parse(nil, s, zone); got != tv {
					t.Errorf("%s: Parse(%q) = %v, want %v", loc, s, got, tv)
				}
			}
		}
	}
}

func TestParseFormattedFallback(t *testing.T) {
	zone := datetime.LocationZone(time.FixedZone("Test", 9*3600))
	for _, tc := range []struct{ input, equivalent string }{
		{
			input:      "Thu, 32 Jan 0005 00:00:00 GMT",
			equivalent: "2032-01-05T00:00:00Z",
		},
		{
			input:      "thu, 02 jAn 2020 03:04:05 gmt",
			equivalent: "2020-01-02T03:04:05Z",
		},
		{
			input:      "Thursday, 02 January 2020 03:04:05 GMT",
			equivalent: "2020-01-02T03:04:05Z",
		},
		{
			input:      "Thu Jan 02 2020 03:04:05 GMT+0900 (outer (inner)) ",
			equivalent: "2020-01-01T18:04:05Z",
		},
		{
			input:      "Thu Jan 01 1970 00:00:00 GMT+0000 (UTC) (foo)",
			equivalent: "1970-01-01T00:00:00Z",
		},
		{
			input:      "Thu Jan 02 2020 03:04:05 GMT+0900 (unclosed",
			equivalent: "2020-01-01T18:04:05Z",
		},
		{
			input:      "Thu Jan 02 2020 03:04:05",
			equivalent: "2020-01-02T03:04:05",
		},
		{
			input:      "Thu, 02 Jan 20 03:04:05 GMT",
			equivalent: "2020-01-02T03:04:05Z",
		},
		{
			input:      "Thu Jan 02 2020 03:04:05 GMT+01:30",
			equivalent: "2020-01-02T01:34:05Z",
		},
		{
			input:      "Thu, 02 Jan 2020 03:04:05.123 GMT",
			equivalent: "2020-01-02T03:04:05.123Z",
		},
		{
			input:      "Thu, 31 Feb 2020 24:00:00 GMT",
			equivalent: "2020-03-03T00:00:00Z",
		},
		{
			input:      "Sat, 01-Jan-2000 08:00:00 UT",
			equivalent: "2000-01-01T08:00:00Z",
		},
		{
			input:      "Saturday, 01-Jan-00 08:00:00 GMT+000",
			equivalent: "2000-01-01T08:00:00Z",
		},
		{
			input:      "Jan-01-2000 08:00:00 UT",
			equivalent: "2000-01-01T08:00:00Z",
		},
		{
			input:      "2000-Jan-01 08:00:00 UT",
			equivalent: "2000-01-01T08:00:00Z",
		},
		{
			input:      "Sat, 01/01 2000 08:00:00 UT",
			equivalent: "2000-01-01T08:00:00Z",
		},
		{
			input:      "2016/01/02 10:00 GMT-123",
			equivalent: "2016-01-02T11:23:00Z",
		},
		{
			input:      "1 January -1 UTC",
			equivalent: "-000001-01-01T00:00:00Z",
		},
	} {
		if got, want := datetime.Parse(nil, tc.input, zone), datetime.Parse(nil, tc.equivalent, zone); got != want {
			t.Errorf("Parse(%q) = %v, want %v", tc.input, got, want)
		}
	}
	for _, s := range []string{
		"Thu, 02 Jan 2020 03:04:05 GMT garbage",
		"Thu Jan 01 1970 00:00:00 GMT+0000 (UTC) INVALID GARBAGE (foo)",
		"Thu Jan 01 1970 00:00:00 GMT+0000 (UTC) trailing garbage)",
		"Thu Jan 01 1970 00:00:00 GMT+0000 (unmatched ) paren)",
		"Thu Jan 02 2020 03:04:05 GMT+09000",
		"Thu Jan 02 2020 03:04:05 GMT+2400",
		"Thu Jan 02 2020 03:04:05 GMT+0060",
		"Jan 1, 1970 00:00:00 +2360",
		"Jan 1, 1970 00:00:00 -24",
		"Jan 1, 1970 00:00:00 +01:60",
		"Jan 1, 1970 00:00:00 EST+0500",
		"Thu, 02 Jan 2020 24:00:01 GMT",
		"Thu, 02 Jan 2020 03:60:00 GMT",
		"Thu, 02 Jan 2020 03:04:60 GMT",
		"Thu, 00 Jan 2020 03:04:05 GMT",
		"Thu, 02 Xxx 2020 03:04:05 GMT",
		"Sat, 13 Sep 275760 00:00:01 GMT",
		"2016/01/02 10:00 GMT-160",
		"2016/01/02 10:00 GMT-08000",
		"01/01",
		"01/01 2000 2001",
		"01-Jan--2000",
		"-1-Jan-2000",
		"01-Jan-2000-",
	} {
		if got := datetime.Parse(nil, s, zone); !math.IsNaN(got) {
			t.Errorf("Parse(%q) = %v, want NaN", s, got)
		}
	}
}

func TestParseSpaceSeparated(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	zone := datetime.LocationZone(loc)
	for _, tc := range []struct{ input, equivalent string }{
		{
			input:      "2021-3-14 2:30",
			equivalent: "2021-03-14T02:30:00",
		},
		{
			input:      "-000001-1-2 3:4:5.678+0130",
			equivalent: "-000001-01-02T03:04:05.678+01:30",
		},
		{
			input:      "1997-3-8 1:1:1-07",
			equivalent: "1997-03-08T01:01:01-07:00",
		},
		{
			input:      "1997-3-8 1:1Z",
			equivalent: "1997-03-08T01:01:00Z",
		},
		{
			input:      "1979-01-11 08:00 GMT",
			equivalent: "1979-01-11T08:00:00Z",
		},
		{
			input:      "2005-05-05 05:05:05 GMT+0900",
			equivalent: "2005-05-04T20:05:05Z",
		},
		{
			input:      "2005-05-05 05:05:05 GMT-123",
			equivalent: "2005-05-05T06:28:05Z",
		},
		{
			input:      "2005-05-05 05:05:05 PST",
			equivalent: "2005-05-05T13:05:05Z",
		},
		{
			input:      "2005-05-05 05:05:05 +05:30",
			equivalent: "2005-05-04T23:35:05Z",
		},
	} {
		if got, want := datetime.Parse(nil, tc.input, zone), datetime.Parse(nil, tc.equivalent, zone); got != want {
			t.Errorf("Parse(%q) = %v, want %v", tc.input, got, want)
		}
	}
	for _, s := range []string{
		"1997-003-8 1:1",
		"1997-3-008 1:1",
		"1997-3 1:1",
		"1997-3-8 1:001",
		"1997-3-8 1:1+0160",
		"2005-05-05 05:05:05 ",
		"2005-05-05 05:05:05 GMT ",
		"2005-05-05 05:05:05 EST+0500",
		"2005-05-05T05:05:05 GMT",
	} {
		if got := datetime.Parse(nil, s, zone); !math.IsNaN(got) {
			t.Errorf("Parse(%q) = %v, want NaN", s, got)
		}
	}
}

type pollCounter int

func (p *pollCounter) Poll() {
	*p++
}

func TestParsePolled(t *testing.T) {
	// Each of the formats polls over a long run that it reads, and the long run does not
	// change the result.
	zone := datetime.LocationZone(time.UTC)
	long := 1 << 20
	for _, tc := range []struct {
		name  string
		input string
		want  float64
	}{
		{
			name:  "fraction",
			input: "2020-01-01T00:00:00.123" + strings.Repeat("9", long) + "Z",
			want:  1577836800123,
		},
		{
			name:  "spaces",
			input: "Jan 1 2020" + strings.Repeat(" ", long),
			want:  1577836800000,
		},
		{
			name:  "comment",
			input: "Jan 1 2020 (" + strings.Repeat("x", long) + ")",
			want:  1577836800000,
		},
		{
			name:  "comment of a formatted date",
			input: "Wed Jan 01 2020 00:00:00 GMT+0000 (" + strings.Repeat("x", long) + ")",
			want:  1577836800000,
		},
		{
			name:  "number",
			input: "Jan 1 " + strings.Repeat("0", long) + "2020",
			want:  1577836800000,
		},
	} {
		var polls pollCounter
		if got := datetime.Parse(&polls, tc.input, zone); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
		if polls < 8 {
			t.Errorf("%s: got %d polls, want at least 8", tc.name, polls)
		}
	}
}

func TestParseUTCOnlyNeedsZoneForUnmatchedComment(t *testing.T) {
	got, ok := datetime.ParseUTCOnly(nil, "Thu Jan 01 1970 00:00:00 GMT+0000 (a)b)")
	if ok || !math.IsNaN(got) {
		t.Errorf("ParseUTCOnly = (%v, %v), want (NaN, false)", got, ok)
	}
}

func TestParseUTCOnlyCompactOffset(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  float64
	}{
		{
			input: "2009-07-23T00:53:21.001-0700",
			want:  1248335601001,
		},
		{
			input: "2009-07-23T00:53:21.001+0530",
			want:  1248290601001,
		},
		{
			input: "1979-01-11 08:00 GMT",
			want:  284889600000,
		},
	} {
		got, ok := datetime.ParseUTCOnly(nil, tc.input)
		if !ok || got != tc.want {
			t.Errorf("ParseUTCOnly(%q) = (%v, %v), want (%v, true)", tc.input, got, ok, tc.want)
		}
	}
}

func TestParseLongTimeZoneNamePoll(t *testing.T) {
	longName := "a)b" + strings.Repeat("\x80", poll.Interval*2)
	tz := datetime.LocationZone(time.FixedZone(longName, 0))
	input := "Thu Jan 01 1970 00:00:00 GMT+0000 (a)b\uFFFD)"

	var polls int
	got := datetime.Parse(poll.Func(func() {
		polls++
	}), input, tz)
	if got != 0 {
		t.Errorf("Parse = %v, want 0", got)
	}
	if polls == 0 {
		t.Error("Parse did not poll while converting long host time zone name")
	}

	type stopSignal struct{}
	var cancelled bool
	func() {
		defer func() {
			if r := recover(); r == (stopSignal{}) {
				cancelled = true
			} else if r != nil {
				panic(r)
			}
		}()
		datetime.Parse(poll.Func(func() {
			panic(stopSignal{})
		}), input, tz)
	}()
	if !cancelled {
		t.Error("Parse did not cancel when poller panicked on long host time zone name")
	}
}

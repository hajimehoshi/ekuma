// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !js

package datetime_test

import (
	"encoding/binary"
	"errors"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hajimehoshi/ekuma/internal/datetime"
)

type synthType struct {
	offset int32
	isDST  bool
	abbr   string
}

type synthTransition struct {
	when  int64
	index uint8
}

// buildTZif synthesizes a valid RFC 9636 TZif v3 binary payload.
func buildTZif(types []synthType, transitions []synthTransition, footer string) []byte {
	return buildTZifVersion('3', types, transitions, footer)
}

// buildTZifVersion synthesizes a valid RFC 9636 TZif binary payload with the given version ('2', '3', or '4').
func buildTZifVersion(version byte, types []synthType, transitions []synthTransition, footer string) []byte {
	be := binary.BigEndian
	var abbrBuf []byte
	abbrIdx := make([]byte, len(types))
	for i, typ := range types {
		abbrIdx[i] = byte(len(abbrBuf))
		abbrBuf = append(abbrBuf, typ.abbr...)
		abbrBuf = append(abbrBuf, 0)
	}

	var data []byte
	// Block 1: empty 32-bit v1 compatibility header/block.
	data = append(data, 'T', 'Z', 'i', 'f', version)
	data = append(data, make([]byte, 15+3*4)...)
	data = be.AppendUint32(data, 0)                  // timecnt
	data = be.AppendUint32(data, uint32(len(types))) // typecnt
	data = be.AppendUint32(data, uint32(len(abbrBuf)))
	for i, typ := range types {
		data = be.AppendUint32(data, uint32(typ.offset))
		if typ.isDST {
			data = append(data, 1)
		} else {
			data = append(data, 0)
		}
		data = append(data, abbrIdx[i])
	}
	data = append(data, abbrBuf...)

	// Block 2: 64-bit block.
	data = append(data, 'T', 'Z', 'i', 'f', version)
	data = append(data, make([]byte, 15+3*4)...)
	data = be.AppendUint32(data, uint32(len(transitions)))
	data = be.AppendUint32(data, uint32(len(types)))
	data = be.AppendUint32(data, uint32(len(abbrBuf)))
	for _, tr := range transitions {
		data = be.AppendUint64(data, uint64(tr.when))
	}
	for _, tr := range transitions {
		data = append(data, tr.index)
	}
	for i, typ := range types {
		data = be.AppendUint32(data, uint32(typ.offset))
		if typ.isDST {
			data = append(data, 1)
		} else {
			data = append(data, 0)
		}
		data = append(data, abbrIdx[i])
	}
	data = append(data, abbrBuf...)
	data = append(data, '\n')
	data = append(data, footer...)
	data = append(data, '\n')
	return data
}

// verifyZoneSelfConsistency checks that z.Transition(sec, true/false) agrees 100% with
// scanning z.OffsetSeconds across [from, to). Extra points (e.g. explicit transition times)
// and the transitions reported by z ensure sub-hour periods are also observed by the scanner.
func verifyZoneSelfConsistency(t *testing.T, label string, z datetime.Zone, from, to int64, extra ...int64) []int64 {
	t.Helper()
	var forward []int64
	for cur := from; ; {
		tr, ok := z.Transition(cur, true)
		if !ok || tr >= to {
			break
		}
		if tr <= cur {
			t.Errorf("%s: Transition(%d, true) = %d (non-increasing)", label, cur, tr)
			break
		}
		forward = append(forward, tr)
		cur = tr
	}
	var backward []int64
	for cur := to; ; {
		tr, ok := z.Transition(cur, false)
		if !ok || tr <= from {
			break
		}
		if tr >= cur {
			t.Errorf("%s: Transition(%d, false) = %d (non-decreasing)", label, cur, tr)
			break
		}
		backward = append(backward, tr)
		cur = tr
	}
	slices.Reverse(backward)

	pts := make([]int64, 0, len(extra)+len(forward)+len(backward))
	pts = append(pts, extra...)
	pts = append(pts, forward...)
	pts = append(pts, backward...)
	want := scanOffsetTransitionsWithPoints(z, from, to, pts)

	if !slices.Equal(forward, want) {
		t.Errorf("%s: forward transitions != scanned\nforward: %v\nwant:    %v", label, forward, want)
	}
	if !slices.Equal(backward, want) {
		t.Errorf("%s: backward transitions != scanned\nbackward: %v\nwant:     %v", label, backward, want)
	}
	return want
}

// verifyBeforeFirstTransition checks that z uses initial, the time type 0, before the first
// explicit transition (RFC 9636 section 3.2). It returns the time from which Go's time package
// is a valid reference: the first explicit transition, or math.MinInt64 if there is none.
// Before that time, Go's time package can select another type by a heuristic.
func verifyBeforeFirstTransition(t *testing.T, z datetime.Zone, initial synthType, transitions []int64) int64 {
	t.Helper()
	if len(transitions) == 0 {
		return math.MinInt64
	}
	first := transitions[0]
	want := datetime.ExactOffsetSec(initial.offset)
	if want <= -86370 || want >= 86370 {
		// Offsets that round to 24 hours or more are replaced with UTC.
		want = 0
	}
	if got := z.OffsetSeconds(first - 1); got != want {
		t.Errorf("sec=%d: OffsetSeconds=%d before the first transition, want %d of type 0", first-1, got, want)
	}
	if got := z.IsDST(first - 1); got != initial.isDST {
		t.Errorf("sec=%d: IsDST=%v before the first transition, want %v of type 0", first-1, got, initial.isDST)
	}
	return first
}

func scanOffsetTransitionsWithPoints(z datetime.Zone, from, to int64, extra []int64) []int64 {
	pts := make([]int64, 0, len(extra)*3+2)
	for _, p := range extra {
		for _, q := range []int64{p - 1, p, p + 1} {
			if q > from && q < to {
				pts = append(pts, q)
			}
		}
	}
	slices.Sort(pts)
	pts = slices.Compact(pts)

	var transitions []int64
	prev := from
	prevOff := z.OffsetSeconds(prev)
	record := func(cur int64) {
		if cur <= prev || cur >= to {
			return
		}
		off := z.OffsetSeconds(cur)
		if off != prevOff {
			lo, hi := prev, cur
			for hi-lo > 1 {
				mid := lo + (hi-lo)/2
				if z.OffsetSeconds(mid) == prevOff {
					lo = mid
				} else {
					hi = mid
				}
			}
			transitions = append(transitions, hi)
			prevOff = z.OffsetSeconds(hi)
			prev = hi
			if cur > hi && z.OffsetSeconds(cur) != prevOff {
				// Handle a second transition between hi and cur.
				for s := hi + 1; s <= cur; s++ {
					if o := z.OffsetSeconds(s); o != prevOff {
						transitions = append(transitions, s)
						prevOff = o
					}
				}
			}
		}
		prev = cur
	}

	pi := 0
	for day := from; day < to; day += 86400 {
		for pi < len(pts) && pts[pi] < day {
			record(pts[pi])
			pi++
		}
		record(day)
		record(day + 1)
		for h := int64(3600); h < 86400; h += 3600 {
			for pi < len(pts) && pts[pi] < day+h {
				record(pts[pi])
				pi++
			}
			record(day + h)
		}
	}
	for pi < len(pts) {
		record(pts[pi])
		pi++
	}
	record(to - 1)
	return transitions
}

func TestTZifOracleAdversarial(t *testing.T) {
	y := func(year int, month time.Month, day, hour int) int64 {
		return time.Date(year, month, day, hour, 0, 0, 0, time.UTC).Unix()
	}

	for _, tc := range []struct {
		name              string
		types             []synthType
		transitions       []synthTransition
		footer            string
		from, to          int64
		yearSpanningPOSIX bool // Go stdlib evaluates POSIX extend in UTC year Y, diverging from RFC 9636
	}{
		{
			name: "pre-1970 transitions and 1969-1970 crossing",
			types: []synthType{
				{offset: -18000, abbr: "EST"},
				{offset: -14400, isDST: true, abbr: "EDT"},
				{offset: -10800, abbr: "AST"},
			},
			transitions: []synthTransition{
				{when: y(1968, 4, 28, 7), index: 1},
				{when: y(1968, 10, 27, 6), index: 0},
				{when: -86400, index: 1},
				{when: -1, index: 0},
				{when: 0, index: 2},
				{when: 1, index: 0},
				{when: 86400, index: 1},
			},
			footer: "EST5EDT,M3.2.0,M11.1.0",
			from:   y(1968, 1, 1, 0),
			to:     y(1972, 1, 1, 0),
		},
		{
			name: "leap year boundaries 1968 and 2040",
			types: []synthType{
				{offset: 0, abbr: "UTC"},
				{offset: 3600, isDST: true, abbr: "BST"},
			},
			transitions: []synthTransition{
				{when: y(1968, 2, 29, 0), index: 1},
				{when: y(1968, 12, 31, 23), index: 0},
				{when: y(2000, 2, 29, 12), index: 1},
				{when: y(2000, 12, 31, 23), index: 0},
			},
			footer: "GMT0BST,M3.5.0/1,M10.5.0",
			from:   y(1967, 12, 1, 0),
			to:     y(1971, 1, 1, 0),
		},
		{
			name: "post-table leap year 2040",
			types: []synthType{
				{offset: 0, abbr: "UTC"},
			},
			footer: "GMT0BST,M3.5.0/1,M10.5.0",
			from:   y(2039, 1, 1, 0),
			to:     y(2042, 1, 1, 0),
		},
		{
			name: "year-spanning 0/0,J365/25 negative offset",
			types: []synthType{
				{offset: -18000, abbr: "EST"},
			},
			footer:            "EST5EDT,0/0,J365/25",
			from:              y(1968, 1, 1, 0),
			to:                y(1972, 1, 1, 0),
			yearSpanningPOSIX: true,
		},
		{
			name: "year-spanning 0/0,J365/25 positive +14 offset",
			types: []synthType{
				{offset: 14 * 3600, abbr: "+14"},
			},
			footer:            "<+14>-14<+15>,0/0,J365/25",
			from:              y(2023, 1, 1, 0),
			to:                y(2027, 1, 1, 0),
			yearSpanningPOSIX: true,
		},
		{
			name: "year-spanning 0/0,365/25 zero-based julian",
			types: []synthType{
				{offset: -14 * 3600, abbr: "-14"},
			},
			footer:            "<-14>+14<-13>,0/0,365/25",
			from:              y(2023, 1, 1, 0),
			to:                y(2027, 1, 1, 0),
			yearSpanningPOSIX: true,
		},
		{
			name: "year-spanning M12.5.0/25",
			types: []synthType{
				{offset: -18000, abbr: "EST"},
			},
			footer:            "EST5EDT,M3.2.0,M12.5.0/25",
			from:              y(2023, 1, 1, 0),
			to:                y(2027, 1, 1, 0),
			yearSpanningPOSIX: true,
		},
		{
			name: "extreme +-14h to +-23:59 offsets",
			types: []synthType{
				{offset: -14 * 3600, abbr: "-14"},
				{offset: 14 * 3600, abbr: "+14"},
				{offset: 23*3600 + 59*60, abbr: "+2359"},
				{offset: -(23*3600 + 59*60), abbr: "-2359"},
				{offset: 86369, abbr: "MAXP"},
				{offset: -86369, abbr: "MAXN"},
			},
			transitions: []synthTransition{
				{when: y(2020, 1, 1, 0), index: 1},
				{when: y(2020, 4, 1, 0), index: 2},
				{when: y(2020, 7, 1, 0), index: 3},
				{when: y(2020, 10, 1, 0), index: 4},
				{when: y(2021, 1, 1, 0), index: 5},
			},
			footer: "<-14>+14",
			from:   y(2019, 11, 1, 0),
			to:     y(2022, 1, 1, 0),
		},
		{
			name: "invalid >=24h offsets mixed with valid",
			types: []synthType{
				{offset: 3600, abbr: "CET"},
				{offset: 86370, abbr: "BAD1"},
				{offset: 86400, abbr: "BAD2"},
				{offset: -86370, abbr: "BAD3"},
				{offset: -90000, abbr: "BAD4"},
				{offset: 7200, isDST: true, abbr: "CEST"},
			},
			transitions: []synthTransition{
				{when: y(2020, 2, 1, 0), index: 1},
				{when: y(2020, 4, 1, 0), index: 2},
				{when: y(2020, 6, 1, 0), index: 3},
				{when: y(2020, 8, 1, 0), index: 4},
				{when: y(2020, 10, 1, 0), index: 5},
			},
			footer: "CET-1CEST,M3.5.0,M10.5.0/3",
			from:   y(2020, 1, 1, 0),
			to:     y(2022, 1, 1, 0),
		},
		{
			name: "sub-minute historical LMT transitions",
			types: []synthType{
				{offset: -52, abbr: "LMT"},
				{offset: -1, abbr: "LMT"},
				{offset: -59, abbr: "LMT"},
				{offset: -60, abbr: "LMT"},
				{offset: 30, abbr: "LMT"},
				{offset: 0, abbr: "GMT"},
			},
			transitions: []synthTransition{
				{when: y(1900, 1, 1, 0), index: 1},
				{when: y(1905, 1, 1, 0), index: 2},
				{when: y(1910, 1, 1, 0), index: 3},
				{when: y(1915, 1, 1, 0), index: 4},
				{when: y(1920, 1, 1, 0), index: 5},
			},
			footer: "GMT0",
			from:   y(1899, 1, 1, 0),
			to:     y(1921, 1, 1, 0),
		},
		{
			name: "consecutive same-direction DST gaps",
			types: []synthType{
				{offset: 0, abbr: "STD"},
				{offset: 3600, isDST: true, abbr: "DST1"},
				{offset: 7200, isDST: true, abbr: "DST2"},
				{offset: 10800, isDST: true, abbr: "DST3"},
			},
			transitions: []synthTransition{
				{when: y(2024, 3, 10, 2), index: 1},
				{when: y(2024, 3, 10, 12), index: 2},
				{when: y(2024, 3, 11, 2), index: 3},
			},
			footer: "",
			from:   y(2024, 3, 9, 0),
			to:     y(2024, 3, 13, 0),
		},
		{
			name: "abbreviation-only transitions",
			types: []synthType{
				{offset: 3600, abbr: "A1"},
				{offset: 3600, abbr: "A2"},
				{offset: 3600, isDST: true, abbr: "A3"},
				{offset: 7200, isDST: true, abbr: "B1"},
				{offset: 7200, abbr: "B2"},
			},
			transitions: []synthTransition{
				{when: y(2022, 1, 1, 0), index: 1},
				{when: y(2022, 2, 1, 0), index: 2},
				{when: y(2022, 3, 1, 0), index: 3},
				{when: y(2022, 4, 1, 0), index: 4},
				{when: y(2022, 5, 1, 0), index: 0},
			},
			footer: "<A1>-1",
			from:   y(2021, 12, 1, 0),
			to:     y(2022, 7, 1, 0),
		},
		{
			name: "negative DST Dublin-style",
			types: []synthType{
				{offset: 3600, abbr: "IST"},
			},
			footer: "IST-1GMT0,M10.5.0,M3.5.0/1",
			from:   y(2024, 1, 1, 0),
			to:     y(2027, 1, 1, 0),
		},
		{
			name: "southern hemisphere Sydney-style",
			types: []synthType{
				{offset: 10 * 3600, abbr: "AEST"},
			},
			footer: "AEST-10AEDT,M10.1.0,M4.1.0/3",
			from:   y(2024, 1, 1, 0),
			to:     y(2027, 1, 1, 0),
		},
		{
			name: "extended negative and >24h POSIX rule times",
			types: []synthType{
				{offset: 7200, abbr: "EET"},
			},
			footer: "EET-2EEST,M3.5.0/-2,M10.5.0/26",
			from:   y(2024, 1, 1, 0),
			to:     y(2027, 1, 1, 0),
		},
		{
			name: "julian Jn and zero-based n mid-year",
			types: []synthType{
				{offset: -18000, abbr: "EST"},
			},
			footer: "EST5EDT,J60/2,300/3",
			from:   y(2023, 1, 1, 0),
			to:     y(2026, 1, 1, 0),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := buildTZif(tc.types, tc.transitions, tc.footer)

			tzifZ, err := datetime.ParseTZif(data)
			if err != nil {
				t.Fatalf("ParseTZif failed: %v", err)
			}
			loc, err := time.LoadLocationFromTZData("America/New_York", data)
			if err != nil {
				t.Fatalf("LoadLocationFromTZData failed: %v", err)
			}
			_, locZ, ok := datetime.ZoneOf(datetime.LocationZone(loc))
			if !ok {
				t.Fatal("ZoneOf(LocationZone(loc)) failed")
			}

			extra := make([]int64, len(tc.transitions))
			for i, tr := range tc.transitions {
				extra[i] = tr.when
			}
			tzifTr := verifyZoneSelfConsistency(t, "tzifZone", tzifZ, tc.from, tc.to, extra...)
			locTr := verifyZoneSelfConsistency(t, "locationZone", locZ, tc.from, tc.to, extra...)

			if tc.yearSpanningPOSIX {
				// All-year DST rules (0/0,J365/25 and 0/0,365/25) have no transitions in RFC 9636.
				if tc.footer == "EST5EDT,0/0,J365/25" || tc.footer == "<+14>-14<+15>,0/0,J365/25" || tc.footer == "<-14>+14<-13>,0/0,365/25" {
					if len(tzifTr) != 0 {
						t.Errorf("RFC 9636 permanent DST rule %q: got transitions %v, want none", tc.footer, tzifTr)
					}
				}
				return
			}
			if !slices.Equal(tzifTr, locTr) {
				t.Errorf("transitions mismatch:\ntzif: %v\nloc:  %v", tzifTr, locTr)
			}

			// Verify OffsetSeconds, Offset, and String at every transition boundary and sample points.
			probes := []int64{tc.from, tc.to - 1}
			for _, tr := range tzifTr {
				probes = append(probes, tr-1, tr, tr+1)
			}
			step := max(int64(86400), (tc.to-tc.from)/200)
			for sec := tc.from; sec < tc.to; sec += step {
				probes = append(probes, sec)
			}
			for _, sec := range probes {
				gotOff := tzifZ.OffsetSeconds(sec)
				wantOff := locZ.OffsetSeconds(sec)
				if gotOff != wantOff {
					t.Errorf("sec=%d: tzif OffsetSeconds=%d != loc OffsetSeconds=%d", sec, gotOff, wantOff)
				}
				ms := float64(sec) * 1000
				tzOff, tzName := tzifZ.Offset(ms)
				locOff, locName := locZ.Offset(ms)
				if tzOff != locOff || tzName != locName {
					t.Errorf("sec=%d: tzif Offset=(%v,%q) != loc Offset=(%v,%q)", sec, tzOff, tzName, locOff, locName)
				}
				if got, want := datetime.String(nil, ms, tzOff, tzName), datetime.String(nil, ms, locOff, locName); got != want {
					t.Errorf("sec=%d: tzif String=%q != loc String=%q", sec, got, want)
				}
				for _, next := range []bool{true, false} {
					t1, ok1 := tzifZ.Transition(sec, next)
					t2, ok2 := locZ.Transition(sec, next)
					if ok1 != ok2 || t1 != t2 {
						t.Errorf("sec=%d next=%v: tzif Transition=(%d,%v) != loc Transition=(%d,%v)", sec, next, t1, ok1, t2, ok2)
					}
				}
			}
		})
	}
}

func TestTZifOracleSystemZones(t *testing.T) {
	const dir = "/usr/share/zoneinfo"
	if _, err := os.Stat(filepath.Join(dir, "America/New_York")); err != nil {
		t.Skip("no /usr/share/zoneinfo")
	}
	probes := []int64{
		time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC).Unix(),
		time.Date(1968, 6, 1, 0, 0, 0, 0, time.UTC).Unix(),
		time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC).Unix(),
		time.Date(2024, 2, 29, 12, 0, 0, 0, time.UTC).Unix(),
		time.Date(2025, 7, 1, 0, 0, 0, 0, time.UTC).Unix(),
		time.Date(2040, 6, 1, 0, 0, 0, 0, time.UTC).Unix(),
	}
	for _, id := range datetime.PrimaryZones() {
		data, err := os.ReadFile(filepath.Join(dir, id))
		if err != nil {
			continue
		}
		tzifZ, err := datetime.ParseTZif(data)
		if err != nil {
			t.Errorf("%s: ParseTZif: %v", id, err)
			continue
		}
		loc, err := time.LoadLocationFromTZData(id, data)
		if err != nil {
			t.Errorf("%s: LoadLocationFromTZData: %v", id, err)
			continue
		}
		_, locZ, ok := datetime.ZoneOf(datetime.LocationZone(loc))
		if !ok {
			t.Errorf("%s: ZoneOf failed", id)
			continue
		}
		for _, sec := range probes {
			if g, w := tzifZ.OffsetSeconds(sec), locZ.OffsetSeconds(sec); g != w {
				t.Errorf("%s sec=%d: tzif OffsetSeconds=%d != loc=%d", id, sec, g, w)
			}
			if g, w := tzifZ.IsDST(sec), locZ.IsDST(sec); g != w {
				t.Errorf("%s sec=%d: tzif IsDST=%v != loc=%v", id, sec, g, w)
			}
			for _, next := range []bool{true, false} {
				t1, ok1 := tzifZ.Transition(sec, next)
				t2, ok2 := locZ.Transition(sec, next)
				if ok1 != ok2 || t1 != t2 {
					t.Errorf("%s sec=%d next=%v: tzif Transition=(%d,%v) != loc=(%d,%v)", id, sec, next, t1, ok1, t2, ok2)
				}
			}
		}
	}
}

func TestTZifOracleRandomProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(20261214, 42))
	offsets := []int32{
		-86400, -86370, -86369, -50400, -18000, -3600, -60, -59, -52, -1,
		0, 1, 30, 60, 3600, 19800, 50400, 86369, 86370, 86400,
	}
	footers := []string{
		"",
		"UTC0",
		"EST5",
		"<+14>-14",
		"EST5EDT,M3.2.0,M11.1.0",
		"AEST-10AEDT,M10.1.0,M4.1.0/3",
		"IST-1GMT0,M10.5.0,M3.5.0/1",
		"CET-1CEST,M3.5.0/2,M10.5.0/3",
		"FOO4BAR,J60/2,J300/2",
		"FOO4BAR,60/2,300/2",
	}
	abbrs := []string{"LMT", "STD", "DST", "ALT", "+05", "-03"}

	for iter := range 40 {
		numTypes := 2 + rng.IntN(4)
		types := make([]synthType, numTypes)
		for i := range types {
			types[i] = synthType{
				offset: offsets[rng.IntN(len(offsets))],
				isDST:  i > 0 && rng.IntN(2) == 1,
				abbr:   abbrs[i%len(abbrs)],
			}
		}

		numTr := rng.IntN(8)
		var transitions []synthTransition
		cur := time.Date(1965, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
		for range numTr {
			cur += int64(3600 + rng.IntN(365*86400))
			transitions = append(transitions, synthTransition{
				when:  cur,
				index: uint8(rng.IntN(numTypes)),
			})
		}
		footer := footers[rng.IntN(len(footers))]
		data := buildTZif(types, transitions, footer)

		tzifZ, err := datetime.ParseTZif(data)
		if err != nil {
			t.Fatalf("iter %d: ParseTZif: %v", iter, err)
		}
		loc, err := time.LoadLocationFromTZData("America/New_York", data)
		if err != nil {
			t.Fatalf("iter %d: LoadLocationFromTZData: %v", iter, err)
		}
		_, locZ, ok := datetime.ZoneOf(datetime.LocationZone(loc))
		if !ok {
			t.Fatalf("iter %d: ZoneOf failed", iter)
		}

		from := time.Date(1964, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
		to := time.Date(1975, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
		if len(transitions) > 0 && transitions[len(transitions)-1].when > to-3*365*86400 {
			to = transitions[len(transitions)-1].when + 3*365*86400
		}

		extra := make([]int64, len(transitions))
		for i, tr := range transitions {
			extra[i] = tr.when
		}
		tzifTr := verifyZoneSelfConsistency(t, "tzif", tzifZ, from, to, extra...)
		locTr := verifyZoneSelfConsistency(t, "loc", locZ, from, to, extra...)
		firstExplicit := verifyBeforeFirstTransition(t, tzifZ, types[0], extra)
		// Go's time package has a known pre-1970 bug when evaluating POSIX extend rules
		// at negative Unix timestamps (switching a day late with a 1-second midnight blip).
		// Compare transitions at and after 1970 (and all explicit pre-1970 transitions).
		lastExplicit := int64(math.MinInt64)
		if len(transitions) > 0 {
			lastExplicit = transitions[len(transitions)-1].when
		}
		filterComparable := func(trs []int64) []int64 {
			var out []int64
			for _, tr := range trs {
				if tr > firstExplicit && (tr >= 0 || tr < lastExplicit || footer == "") {
					out = append(out, tr)
				}
			}
			return out
		}
		if got, want := filterComparable(tzifTr), filterComparable(locTr); !slices.Equal(got, want) {
			t.Errorf("iter %d (footer=%q): transitions mismatch\ntzif: %v\nloc:  %v", iter, footer, got, want)
		}
	}
}

// byteReader decodes deterministic structured fuzz inputs from a byte slice.
type byteReader struct {
	b []byte
	i int
}

func (r *byteReader) u8() uint8 {
	if r.i >= len(r.b) {
		return 0
	}
	v := r.b[r.i]
	r.i++
	return v
}

func (r *byteReader) u16() uint16 {
	return uint16(r.u8())<<8 | uint16(r.u8())
}

func (r *byteReader) u32() uint32 {
	return uint32(r.u16())<<16 | uint32(r.u16())
}

func formatPOSIXOffset(sec int) string {
	// POSIX TZ offset sign is inverted from UTC offset: UTC-5 is "5", UTC+2 is "-2".
	neg := false
	if sec < 0 {
		neg = true
		sec = -sec
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	var b []byte
	if neg {
		b = append(b, '-')
	}
	b = appendInt(b, h)
	if m != 0 || s != 0 {
		b = append(b, ':')
		b = appendTwoDigits(b, m)
		if s != 0 {
			b = append(b, ':')
			b = appendTwoDigits(b, s)
		}
	}
	return string(b)
}

func appendInt(b []byte, v int) []byte {
	if v == 0 {
		return append(b, '0')
	}
	var tmp [16]byte
	i := len(tmp)
	for v > 0 {
		i--
		tmp[i] = byte('0' + v%10)
		v /= 10
	}
	return append(b, tmp[i:]...)
}

func appendTwoDigits(b []byte, v int) []byte {
	return append(b, byte('0'+v/10), byte('0'+v%10))
}

func formatPOSIXTime(sec int) string {
	var b []byte
	if sec < 0 {
		b = append(b, '-')
		sec = -sec
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	b = appendInt(b, h)
	if m != 0 || s != 0 {
		b = append(b, ':')
		b = appendTwoDigits(b, m)
		if s != 0 {
			b = append(b, ':')
			b = appendTwoDigits(b, s)
		}
	}
	return string(b)
}

func buildStructuredTZif(data []byte, nearClass bool) (payload []byte, initial synthType, extra []int64, from, to, lastExplicit int64, hasFooter, comparable bool) {
	r := &byteReader{b: data}
	version := byte('3')
	if !nearClass && r.u8()%2 == 0 {
		version = '2'
	}

	// Select zone types.
	offsetPool := []int32{
		-50400, -43200, -36000, -18000, -14400, -3600, -1800, -60, -52, -1,
		0, 1, 30, 60, 1800, 3600, 7200, 19800, 36000, 50400, 86369, -86369,
	}
	abbrPool := []string{"STD", "DST", "LMT", "ALT", "+05", "-03"}
	numTypes := 1 + int(r.u8()%4)
	types := make([]synthType, numTypes)
	for i := range types {
		off := offsetPool[int(r.u8())%len(offsetPool)]
		types[i] = synthType{
			offset: off,
			isDST:  i > 0 && r.u8()%2 == 1,
			abbr:   abbrPool[i%len(abbrPool)],
		}
	}

	// Build strictly ascending explicit transitions.
	numTr := int(r.u8() % 6)
	var transitions []synthTransition
	baseYear := int64(2022)
	switch r.u8() % 3 {
	case 0:
		baseYear = 1968
	case 1:
		baseYear = 2000
	}
	cur := time.Date(int(baseYear), 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	for range numTr {
		step := int64(3600) + int64(r.u16()%4096)*900
		cur += step
		transitions = append(transitions, synthTransition{
			when:  cur,
			index: uint8(int(r.u8()) % numTypes),
		})
	}
	lastExplicit = math.MinInt64
	if len(transitions) > 0 {
		lastExplicit = transitions[len(transitions)-1].when
		extra = make([]int64, len(transitions))
		for i, tr := range transitions {
			extra[i] = tr.when
		}
	}

	// Build POSIX TZ footer.
	var footer string
	comparable = true
	if nearClass {
		// Near-class POSIX rules: start and end within <= 20 days of each other, or year-spanning
		// rules (including RFC 9636 v3 extended times < 0 or >= 24h).
		comparable = false
		stdOff := int(offsetPool[int(r.u8())%len(offsetPool)])
		dstOff := stdOff + 3600
		if r.u8()%3 == 0 {
			dstOff = stdOff - 3600
		}
		// Keep POSIX offsets strictly within (-24h, +24h).
		if stdOff <= -86400 || stdOff >= 86400 {
			stdOff = 0
		}
		if dstOff <= -86400 || dstOff >= 86400 {
			dstOff = 3600
		}
		// POSIX sign is inverted from UTC offset.
		prefix := "STD" + formatPOSIXOffset(-stdOff) + "DST" + formatPOSIXOffset(-dstOff)
		switch r.u8() % 5 {
		case 0:
			// Permanent-DST / year-spanning 0/0,J365/25 or 0/0,365/25.
			if r.u8()%2 == 0 {
				footer = prefix + ",0/0,J365/25"
			} else {
				footer = prefix + ",0/0,365/25"
			}
		case 1:
			// Same-month or adjacent-day zero-based Julian rules within +-15 days.
			d1 := int(r.u16() % 366)
			delta := int(r.u8()%31) - 15
			d2 := max(0, min(365, d1+delta))
			t1 := (int(r.u8()%60) - 10) * 3600
			t2 := (int(r.u8()%60) - 10) * 3600
			footer = prefix + "," + string(appendInt(nil, d1)) + "/" + formatPOSIXTime(t1) +
				"," + string(appendInt(nil, d2)) + "/" + formatPOSIXTime(t2)
		case 2:
			// Julian Jn rules within +-15 days.
			d1 := 1 + int(r.u16()%365)
			delta := int(r.u8()%31) - 15
			d2 := max(1, min(365, d1+delta))
			t1 := (int(r.u8()%48) - 6) * 3600
			t2 := (int(r.u8()%48) - 6) * 3600
			footer = prefix + ",J" + string(appendInt(nil, d1)) + "/" + formatPOSIXTime(t1) +
				",J" + string(appendInt(nil, d2)) + "/" + formatPOSIXTime(t2)
		case 3:
			// Month-week rules in the same month (guaranteed Near).
			m := 1 + int(r.u8()%12)
			w1 := 1 + int(r.u8()%5)
			w2 := 1 + int(r.u8()%5)
			wd1 := int(r.u8() % 7)
			wd2 := int(r.u8() % 7)
			t1 := (int(r.u8()%30) - 3) * 3600
			t2 := (int(r.u8()%30) - 3) * 3600
			footer = prefix + ",M" + string(appendInt(nil, m)) + "." + string(appendInt(nil, w1)) + "." + string(appendInt(nil, wd1)) + "/" + formatPOSIXTime(t1) +
				",M" + string(appendInt(nil, m)) + "." + string(appendInt(nil, w2)) + "." + string(appendInt(nil, wd2)) + "/" + formatPOSIXTime(t2)
		case 4:
			// Year-boundary straddling rules (Dec -> Jan or Jan -> Dec).
			t1 := int(r.u8()%30) * 3600
			t2 := (int(r.u8()%30) - 4) * 3600
			footer = prefix + ",M12.5.0/" + formatPOSIXTime(t1) + ",M1.1.0/" + formatPOSIXTime(t2)
		}
		hasFooter = true
	} else {
		footerKind := r.u8() % 6
		stdOff := int(offsetPool[int(r.u8())%len(offsetPool)])
		if stdOff <= -86400 || stdOff >= 86400 {
			stdOff = 0
		}
		dstOff := stdOff + 3600
		if r.u8()%4 == 0 {
			dstOff = stdOff - 3600
		}
		if dstOff <= -86400 || dstOff >= 86400 {
			dstOff = stdOff
		}
		switch footerKind {
		case 0:
			footer = ""
		case 1:
			footer = "STD" + formatPOSIXOffset(-stdOff)
			hasFooter = true
		case 2:
			// Northern hemisphere month-week rule.
			m1 := 2 + int(r.u8()%4) // Feb..May
			m2 := 8 + int(r.u8()%4) // Aug..Nov
			w1 := 1 + int(r.u8()%5)
			w2 := 1 + int(r.u8()%5)
			wd1 := int(r.u8() % 7)
			wd2 := int(r.u8() % 7)
			t1 := int(r.u8()%20) * 3600
			t2 := int(r.u8()%20) * 3600
			footer = "STD" + formatPOSIXOffset(-stdOff) + "DST" + formatPOSIXOffset(-dstOff) +
				",M" + string(appendInt(nil, m1)) + "." + string(appendInt(nil, w1)) + "." + string(appendInt(nil, wd1)) + "/" + formatPOSIXTime(t1) +
				",M" + string(appendInt(nil, m2)) + "." + string(appendInt(nil, w2)) + "." + string(appendInt(nil, wd2)) + "/" + formatPOSIXTime(t2)
			hasFooter = true
		case 3:
			// Southern hemisphere month-week rule.
			m1 := 9 + int(r.u8()%3) // Sep..Nov
			m2 := 2 + int(r.u8()%3) // Feb..Apr
			w1 := 1 + int(r.u8()%5)
			w2 := 1 + int(r.u8()%5)
			wd1 := int(r.u8() % 7)
			wd2 := int(r.u8() % 7)
			t1 := int(r.u8()%20) * 3600
			t2 := int(r.u8()%20) * 3600
			footer = "STD" + formatPOSIXOffset(-stdOff) + "DST" + formatPOSIXOffset(-dstOff) +
				",M" + string(appendInt(nil, m1)) + "." + string(appendInt(nil, w1)) + "." + string(appendInt(nil, wd1)) + "/" + formatPOSIXTime(t1) +
				",M" + string(appendInt(nil, m2)) + "." + string(appendInt(nil, w2)) + "." + string(appendInt(nil, wd2)) + "/" + formatPOSIXTime(t2)
			hasFooter = true
		case 4:
			// Mid-year Julian Jn rule.
			d1 := 30 + int(r.u8()%90)
			d2 := 200 + int(r.u8()%120)
			t1 := int(r.u8()%20) * 3600
			t2 := int(r.u8()%20) * 3600
			footer = "STD" + formatPOSIXOffset(-stdOff) + "DST" + formatPOSIXOffset(-dstOff) +
				",J" + string(appendInt(nil, d1)) + "/" + formatPOSIXTime(t1) +
				",J" + string(appendInt(nil, d2)) + "/" + formatPOSIXTime(t2)
			hasFooter = true
		case 5:
			// Mid-year zero-based Julian rule.
			d1 := 30 + int(r.u8()%90)
			d2 := 200 + int(r.u8()%120)
			t1 := int(r.u8()%20) * 3600
			t2 := int(r.u8()%20) * 3600
			footer = "STD" + formatPOSIXOffset(-stdOff) + "DST" + formatPOSIXOffset(-dstOff) +
				"," + string(appendInt(nil, d1)) + "/" + formatPOSIXTime(t1) +
				"," + string(appendInt(nil, d2)) + "/" + formatPOSIXTime(t2)
			hasFooter = true
		}
		// Offsets >= 24h or extreme offsets near +-24h can shift a rule across a year boundary
		// where Go stdlib diverges from RFC 9636.
		if stdOff < -50400 || stdOff > 50400 || dstOff < -50400 || dstOff > 50400 {
			comparable = false
		}
	}

	payload = buildTZifVersion(version, types, transitions, footer)
	from = time.Date(int(baseYear), 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	to = time.Date(int(baseYear)+3, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	if lastExplicit > to-2*365*86400 {
		to = lastExplicit + 2*365*86400
	}
	return payload, types[0], extra, from, to, lastExplicit, hasFooter, comparable
}

func FuzzTZifOracle(f *testing.F) {
	f.Add(uint8(0), buildTZif(
		[]synthType{
			{offset: -18000, abbr: "EST"},
			{offset: -14400, isDST: true, abbr: "EDT"},
		},
		[]synthTransition{
			{when: 0, index: 1},
			{when: 86400, index: 0},
		},
		"EST5EDT,M3.2.0,M11.1.0",
	))
	f.Add(uint8(1), []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20})
	f.Add(uint8(1), []byte{0, 3, 10, 11, 12, 2, 1, 0, 50, 1, 20, 4, 3, 5, 2, 1, 4, 3, 2, 1})
	// The first transition is to a DST type and a later one is to type 0,
	// so Go's time package uses type 1 before the first transition.
	f.Add(uint8(1), []byte{1, 2, 4, 5, 0, 4, 1, 2, 0, 0, 48, 2, 0, 0, 0, 0, 4})
	f.Add(uint8(2), []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19})
	f.Add(uint8(2), []byte{1, 0, 5, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10})
	f.Add(uint8(2), []byte{3, 2, 7, 1, 2, 2, 10, 20, 30, 40, 50, 60, 70, 80})
	// Sub-hour POSIX DST interval (59m29s) that falls strictly between hourly scan points.
	f.Add(uint8(2), []byte("0000*1900-\xabM"))

	f.Fuzz(func(t *testing.T, mode uint8, data []byte) {
		if len(data) > 4096 {
			return
		}
		var (
			payload      []byte
			initial      synthType
			extra        []int64
			from, to     int64
			lastExplicit int64
			hasFooter    bool
			comparable   bool
		)
		switch mode % 3 {
		case 0:
			payload = data
			from = time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
			to = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
		case 1:
			payload, initial, extra, from, to, lastExplicit, hasFooter, comparable = buildStructuredTZif(data, false)
		case 2:
			payload, initial, extra, from, to, lastExplicit, hasFooter, comparable = buildStructuredTZif(data, true)
		}

		tzifZ, err := datetime.ParseTZif(payload)
		if err != nil {
			return
		}

		// Never panic on arbitrary valid TZif payloads, including extreme timestamps.
		for _, sec := range []int64{-8.64e12, -86400, -1, 0, 1, 86400, 1700000000, 8.64e12} {
			_ = tzifZ.OffsetSeconds(sec)
			_ = tzifZ.IsDST(sec)
			_, _ = tzifZ.Transition(sec, true)
			_, _ = tzifZ.Transition(sec, false)
		}

		// Algebraic self-consistency: Transition(cur, true/false) must agree 100% with
		// scanning OffsetSeconds across [from, to).
		tzifTr := verifyZoneSelfConsistency(t, "tzif", tzifZ, from, to, extra...)
		for _, tr := range tzifTr {
			if tzifZ.OffsetSeconds(tr-1) == tzifZ.OffsetSeconds(tr) {
				t.Errorf("transition %d did not change OffsetSeconds (%d)", tr, tzifZ.OffsetSeconds(tr))
			}
		}

		firstExplicit := verifyBeforeFirstTransition(t, tzifZ, initial, extra)

		// Differential comparison against Go stdlib time.LoadLocationFromTZData on
		// comparable structured TZif payloads.
		if !comparable {
			return
		}
		loc, err := time.LoadLocationFromTZData("America/New_York", payload)
		if err != nil {
			return
		}
		_, locZ, ok := datetime.ZoneOf(datetime.LocationZone(loc))
		if !ok {
			return
		}
		locTr := verifyZoneSelfConsistency(t, "loc", locZ, from, to, extra...)

		// Go's time package has a known pre-1970 bug when evaluating POSIX extend rules
		// at negative Unix timestamps (switching a day late with a 1-second midnight blip).
		filterComparable := func(trs []int64) []int64 {
			var out []int64
			for _, tr := range trs {
				if tr > firstExplicit && (tr >= 0 || tr < lastExplicit || !hasFooter) {
					out = append(out, tr)
				}
			}
			return out
		}
		gotTr, wantTr := filterComparable(tzifTr), filterComparable(locTr)
		if !slices.Equal(gotTr, wantTr) {
			t.Errorf("transitions mismatch:\ntzif: %v\nloc:  %v", gotTr, wantTr)
		}
		probes := []int64{max(from, firstExplicit), to - 1}
		for _, tr := range gotTr {
			probes = append(probes, tr-1, tr, tr+1)
		}
		for _, sec := range probes {
			if sec < 0 && sec >= lastExplicit && hasFooter {
				continue
			}
			if g, w := tzifZ.OffsetSeconds(sec), locZ.OffsetSeconds(sec); g != w {
				t.Errorf("sec=%d: tzif OffsetSeconds=%d != loc=%d", sec, g, w)
			}
			if g, w := tzifZ.IsDST(sec), locZ.IsDST(sec); g != w {
				t.Errorf("sec=%d: tzif IsDST=%v != loc=%v", sec, g, w)
			}
		}
	})
}

func TestTZifPOSIXOffsetBounds(t *testing.T) {
	baseTypes := []synthType{
		{
			offset: 0,
			abbr:   "UTC",
		},
	}

	for _, tc := range []struct {
		name    string
		version byte
		footer  string
		wantOK  bool
		wantOff datetime.ExactOffsetSec
	}{
		{
			name:    "v2 max 24h offset clamped to UTC",
			version: '2',
			footer:  "<+24>-24",
			wantOK:  true,
			wantOff: 0,
		},
		{
			name:    "v2 rejects 25h offset",
			version: '2',
			footer:  "<+25>-25",
			wantOK:  false,
		},
		{
			name:    "v2 rejects 99h offset",
			version: '2',
			footer:  "<+99>-99",
			wantOK:  false,
		},
		{
			name:    "v2 rejects 3-digit 100h offset",
			version: '2',
			footer:  "<+100>-100",
			wantOK:  false,
		},
		{
			name:    "v2 rejects 3-digit dst offset",
			version: '2',
			footer:  "EST5EDT-100,M3.2.0,M11.1.0",
			wantOK:  false,
		},
		{
			name:    "v3 max 24h offset clamped to UTC",
			version: '3',
			footer:  "<+24>-24",
			wantOK:  true,
			wantOff: 0,
		},
		{
			name:    "v3 rejects 24:00:01 offset",
			version: '3',
			footer:  "<+24>-24:00:01",
			wantOK:  false,
		},
		{
			name:    "v3 rejects 25h offset",
			version: '3',
			footer:  "<+25>-25",
			wantOK:  false,
		},
		{
			name:    "v3 rejects 3-digit 100h offset",
			version: '3',
			footer:  "<+100>-100",
			wantOK:  false,
		},
		{
			name:    "v3 rejects 167h59m59s offset",
			version: '3',
			footer:  "<+167>-167:59:59",
			wantOK:  false,
		},
		{
			name:    "v4 rejects negative 167h offset",
			version: '4',
			footer:  "<-167>+167",
			wantOK:  false,
		},
		{
			name:    "v3 rejects 3-digit dst offset",
			version: '3',
			footer:  "EST5EDT-100,M3.2.0,M11.1.0",
			wantOK:  false,
		},
		{
			name:    "v3 rejects 168h offset",
			version: '3',
			footer:  "<+168>-168",
			wantOK:  false,
		},
		{
			name:    "v4 rejects 4-digit offset",
			version: '4',
			footer:  "<+1000>-1000",
			wantOK:  false,
		},
		{
			name:    "v3 rejects 168h dst offset",
			version: '3',
			footer:  "EST5EDT+168,M3.2.0,M11.1.0",
			wantOK:  false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := buildTZifVersion(tc.version, baseTypes, nil, tc.footer)
			z, err := datetime.ParseTZif(data)
			if !tc.wantOK {
				if !errors.Is(err, datetime.ErrInvalidTZif) {
					t.Errorf("ParseTZif(v%c, %q): err = %v, want ErrInvalidTZif", tc.version, tc.footer, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseTZif(v%c, %q): unexpected error: %v", tc.version, tc.footer, err)
			}
			sec := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC).Unix()
			if got := z.OffsetSeconds(sec); got != tc.wantOff {
				t.Errorf("OffsetSeconds = %d, want %d", got, tc.wantOff)
			}
		})
	}
}

func TestTZifPOSIXLookupEdgeCases(t *testing.T) {
	utc := func(year int, month time.Month, day, hour int) int64 {
		return time.Date(year, month, day, hour, 0, 0, 0, time.UTC).Unix()
	}
	baseTypes := []synthType{
		{
			offset: -18000,
			abbr:   "EST",
		},
	}
	mustParse := func(t *testing.T, footer string) datetime.Zone {
		t.Helper()
		z, err := datetime.ParseTZif(buildTZif(baseTypes, nil, footer))
		if err != nil {
			t.Fatalf("ParseTZif(%q): %v", footer, err)
		}
		return z
	}

	t.Run("cross-year spillover when start(y)==end(y)", func(t *testing.T) {
		z := mustParse(t, "EST5EDT,M1.1.0/-100,J3/-99")
		q := utc(2027, 12, 29, 12)
		if got := z.OffsetSeconds(q); got != -14400 {
			t.Errorf("OffsetSeconds(2027-12-29T12:00Z) = %d, want -14400", got)
		}
		if !z.IsDST(q) {
			t.Errorf("IsDST(2027-12-29T12:00Z) = false, want true")
		}
		verifyZoneSelfConsistency(t, "spillover", z, utc(2025, 1, 1, 0), utc(2030, 1, 1, 0))
	})

	t.Run("leap-year only DST with non-leap start==end", func(t *testing.T) {
		z := mustParse(t, "EST5EDT,59/2,J60/3")
		q := utc(2025, 6, 1, 0)
		if got := z.OffsetSeconds(q); got != -18000 {
			t.Errorf("OffsetSeconds(2025-06-01) = %d, want -18000", got)
		}
		if next, ok := z.Transition(q, true); !ok || next != utc(2028, 2, 29, 7) {
			t.Errorf("Transition(2025-06-01, next) = (%d, %v), want (%d, true)", next, ok, utc(2028, 2, 29, 7))
		}
		if prev, ok := z.Transition(q, false); !ok || prev != utc(2024, 3, 1, 7) {
			t.Errorf("Transition(2025-06-01, prev) = (%d, %v), want (%d, true)", prev, ok, utc(2024, 3, 1, 7))
		}
		// Across non-leap century year 2100 (8-year span).
		q2097 := utc(2097, 6, 1, 0)
		if next, ok := z.Transition(q2097, true); !ok || next != utc(2104, 2, 29, 7) {
			t.Errorf("Transition(2097-06-01, next) = (%d, %v), want (%d, true)", next, ok, utc(2104, 2, 29, 7))
		}
		verifyZoneSelfConsistency(t, "leap-only", z, utc(2024, 1, 1, 0), utc(2029, 1, 1, 0))
	})

	t.Run("southern weekday rule with empty year 2026", func(t *testing.T) {
		z := mustParse(t, "XXX0YYY,M3.1.0/2,J60/3")
		q := utc(2026, 6, 1, 0)
		if got := z.OffsetSeconds(q); got != 3600 {
			t.Errorf("OffsetSeconds(2026-06-01) = %d, want 3600", got)
		}
		if prev, ok := z.Transition(q, false); !ok || prev != utc(2025, 3, 2, 2) {
			t.Errorf("Transition(2026-06-01, prev) = (%d, %v), want (%d, true)", prev, ok, utc(2025, 3, 2, 2))
		}
		if next, ok := z.Transition(q, true); !ok || next != utc(2027, 3, 1, 2) {
			t.Errorf("Transition(2026-06-01, next) = (%d, %v), want (%d, true)", next, ok, utc(2027, 3, 1, 2))
		}
		verifyZoneSelfConsistency(t, "southern-empty-year", z, utc(2025, 1, 1, 0), utc(2028, 1, 1, 0))
	})

	t.Run("rule-order flip across years without Jan 1 jump", func(t *testing.T) {
		z := mustParse(t, "EST5EDT,M3.5.0/2,J87/3")
		beforeJan1 := utc(2030, 1, 1, 0) - 1
		atJan1 := utc(2030, 1, 1, 0)
		if got := z.OffsetSeconds(beforeJan1); got != -18000 {
			t.Errorf("OffsetSeconds(2029-12-31T23:59:59Z) = %d, want -18000", got)
		}
		if got := z.OffsetSeconds(atJan1); got != -18000 {
			t.Errorf("OffsetSeconds(2030-01-01T00:00:00Z) = %d, want -18000", got)
		}
		if next, ok := z.Transition(atJan1, true); !ok || next != utc(2030, 3, 31, 7) {
			t.Errorf("Transition(2030-01-01, next) = (%d, %v), want (%d, true)", next, ok, utc(2030, 3, 31, 7))
		}
		if prev, ok := z.Transition(atJan1, false); !ok || prev != utc(2029, 3, 28, 7) {
			t.Errorf("Transition(2030-01-01, prev) = (%d, %v), want (%d, true)", prev, ok, utc(2029, 3, 28, 7))
		}
		verifyZoneSelfConsistency(t, "rule-order-flip", z, utc(2026, 1, 1, 0), utc(2032, 1, 1, 0))
	})

	t.Run("11-year merged DST interval", func(t *testing.T) {
		z := mustParse(t, "XXX0YYY,M1.1.0/0,J365/145")
		q2035 := utc(2035, 6, 1, 0)
		if got := z.OffsetSeconds(q2035); got != 3600 {
			t.Errorf("OffsetSeconds(2035-06-01) = %d, want 3600", got)
		}
		if next, ok := z.Transition(q2035, true); !ok || next != utc(2046, 1, 6, 0) {
			t.Errorf("Transition(2035-06-01, next) = (%d, %v), want (%d, true)", next, ok, utc(2046, 1, 6, 0))
		}
		q2045 := utc(2045, 6, 1, 0)
		if prev, ok := z.Transition(q2045, false); !ok || prev != utc(2035, 1, 7, 0) {
			t.Errorf("Transition(2045-06-01, prev) = (%d, %v), want (%d, true)", prev, ok, utc(2035, 1, 7, 0))
		}
	})

	t.Run("28-year and 40-year merged DST intervals", func(t *testing.T) {
		// Gap occurs only after a leap year y when y+1 starts on Monday:
		// 2029-01-06, 2057-01-06 (28y), 2085-01-06 (28y), 2125-01-06 (40y across 2100).
		z := mustParse(t, "XXX0YYY,M1.1.0/0,365/145")
		if next, ok := z.Transition(utc(2029, 6, 1, 0), true); !ok || next != utc(2057, 1, 6, 0) {
			t.Errorf("28y Transition(2029-06-01, next) = (%d, %v), want (%d, true)", next, ok, utc(2057, 1, 6, 0))
		}
		if prev, ok := z.Transition(utc(2056, 6, 1, 0), false); !ok || prev != utc(2029, 1, 7, 0) {
			t.Errorf("28y Transition(2056-06-01, prev) = (%d, %v), want (%d, true)", prev, ok, utc(2029, 1, 7, 0))
		}
		if next, ok := z.Transition(utc(2085, 6, 1, 0), true); !ok || next != utc(2125, 1, 6, 0) {
			t.Errorf("40y Transition(2085-06-01, next) = (%d, %v), want (%d, true)", next, ok, utc(2125, 1, 6, 0))
		}
		if prev, ok := z.Transition(utc(2124, 6, 1, 0), false); !ok || prev != utc(2085, 1, 7, 0) {
			t.Errorf("40y Transition(2124-06-01, prev) = (%d, %v), want (%d, true)", prev, ok, utc(2085, 1, 7, 0))
		}
	})

	t.Run("permanent all-year DST and permanent all-year STD", func(t *testing.T) {
		for _, tc := range []struct {
			footer  string
			wantOff datetime.ExactOffsetSec
			wantDST bool
		}{
			{
				footer:  "EST5EDT,0/0,J365/25",
				wantOff: -14400,
				wantDST: true,
			},
			{
				footer:  "EST5EDT,0/0,J365/26",
				wantOff: -14400,
				wantDST: true,
			},
			{
				footer:  "EST5EDT,J365/25,0/0",
				wantOff: -18000,
				wantDST: false,
			},
			{
				footer:  "EST5EDT,J60/2,J60/3",
				wantOff: -18000,
				wantDST: false,
			},
		} {
			z := mustParse(t, tc.footer)
			q := utc(2026, 6, 1, 0)
			if got := z.OffsetSeconds(q); got != tc.wantOff {
				t.Errorf("%s: OffsetSeconds = %d, want %d", tc.footer, got, tc.wantOff)
			}
			if got := z.IsDST(q); got != tc.wantDST {
				t.Errorf("%s: IsDST = %v, want %v", tc.footer, got, tc.wantDST)
			}
			if tr, ok := z.Transition(q, true); ok {
				t.Errorf("%s: Transition(next) = (%d, true), want false", tc.footer, tr)
			}
			if tr, ok := z.Transition(q, false); ok {
				t.Errorf("%s: Transition(prev) = (%d, true), want false", tc.footer, tr)
			}
		}
	})
}

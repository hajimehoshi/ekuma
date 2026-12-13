// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

//go:build !js

package datetime_test

import (
	"encoding/binary"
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
	be := binary.BigEndian
	var abbrBuf []byte
	abbrIdx := make([]byte, len(types))
	for i, typ := range types {
		abbrIdx[i] = byte(len(abbrBuf))
		abbrBuf = append(abbrBuf, typ.abbr...)
		abbrBuf = append(abbrBuf, 0)
	}

	var data []byte
	// Block 1: empty 32-bit v1 compatibility header/block with version '3'.
	data = append(data, "TZif3"...)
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

	// Block 2: 64-bit v3 block.
	data = append(data, "TZif3"...)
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
// ensure sub-hour periods are also observed by the scanner.
func verifyZoneSelfConsistency(t *testing.T, label string, z datetime.Zone, from, to int64, extra ...int64) []int64 {
	t.Helper()
	want := scanOffsetTransitionsWithPoints(z, from, to, extra)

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

	if !slices.Equal(forward, want) {
		t.Errorf("%s: forward transitions != scanned\nforward: %v\nwant:    %v", label, forward, want)
	}
	if !slices.Equal(backward, want) {
		t.Errorf("%s: backward transitions != scanned\nbackward: %v\nwant:     %v", label, backward, want)
	}
	return want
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
				if got, want := datetime.String(ms, tzOff, tzName), datetime.String(ms, locOff, locName); got != want {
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
		// Keep type 0 non-DST so RFC 9636 and Go's lookupFirstZone agree before the first transition.
		types[0].isDST = false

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
				if tr >= 0 || tr < lastExplicit || footer == "" {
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

func FuzzTZifOracle(f *testing.F) {
	f.Add(buildTZif(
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
	f.Fuzz(func(t *testing.T, data []byte) {
		tzifZ, err := datetime.ParseTZif(data)
		if err != nil {
			return
		}
		// Never panic on arbitrary valid TZif payloads.
		for _, sec := range []int64{-8.64e12, -86400, -1, 0, 1, 86400, 1700000000, 8.64e12} {
			_ = tzifZ.OffsetSeconds(sec)
			_ = tzifZ.IsDST(sec)
			_, _ = tzifZ.Transition(sec, true)
			_, _ = tzifZ.Transition(sec, false)
		}
	})
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package temporal_test

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/datetime"
	"github.com/hajimehoshi/ekuma/internal/temporal"
)

type synthZoneTransition struct {
	when   int64
	offset datetime.ExactOffsetSec
	isDST  bool
}

// synthZone is an in-memory datetime.Zone with arbitrary adversarial transitions.
type synthZone struct {
	initial     datetime.ExactOffsetSec
	transitions []synthZoneTransition
}

func (z *synthZone) Offset(t float64) (float64, string) {
	sec := int64(math.Floor(t / 1000))
	return z.OffsetSeconds(sec).Milliseconds(), "SYN"
}

func (z *synthZone) OffsetSeconds(sec int64) datetime.ExactOffsetSec {
	i := z.indexAt(sec)
	if i < 0 {
		return z.initial
	}
	return z.transitions[i].offset
}

func (z *synthZone) IsDST(sec int64) bool {
	i := z.indexAt(sec)
	if i < 0 {
		return false
	}
	return z.transitions[i].isDST
}

func (z *synthZone) Transition(sec int64, next bool) (int64, bool) {
	if len(z.transitions) == 0 {
		return 0, false
	}
	if next {
		i, found := slices.BinarySearchFunc(z.transitions, sec, func(tr synthZoneTransition, target int64) int {
			if tr.when < target {
				return -1
			}
			if tr.when > target {
				return 1
			}
			return 0
		})
		if found {
			i++
		}
		if i >= len(z.transitions) {
			return 0, false
		}
		return z.transitions[i].when, true
	}
	i, _ := slices.BinarySearchFunc(z.transitions, sec, func(tr synthZoneTransition, target int64) int {
		if tr.when < target {
			return -1
		}
		if tr.when > target {
			return 1
		}
		return 0
	})
	i--
	if i < 0 {
		return 0, false
	}
	return z.transitions[i].when, true
}

func (z *synthZone) indexAt(sec int64) int {
	i, found := slices.BinarySearchFunc(z.transitions, sec, func(tr synthZoneTransition, target int64) int {
		if tr.when < target {
			return -1
		}
		if tr.when > target {
			return 1
		}
		return 0
	})
	if found {
		return i
	}
	return i - 1
}

// buildAdversarialZone decodes cfg into a synthetic zone covering fall-back overlaps,
// 24h-46h forward skips, double transitions in one local day, and sub-minute LMT offsets.
func buildAdversarialZone(cfg []byte) (*synthZone, int64) {
	b := func(i int) byte {
		if i < len(cfg) {
			return cfg[i]
		}
		return 0
	}
	// Base anchor around 2024-06-01T00:00:00Z.
	const baseSec int64 = 1717200000

	// Valid ExactOffsetSec values strictly inside (-86370, 86370).
	offsetPool := []int{
		-82800, // -23:00 (allows up to +46h forward skip to +23:00)
		-50400, // -14:00
		-39600, // -11:00 (Pacific/Apia pre-skip)
		-18000, // -05:00
		-14400, // -04:00
		-3541,  // -00:59:01 (sub-minute LMT)
		-52,    // -00:00:52 (sub-minute LMT)
		-1,     // -00:00:01
		0,      // +00:00
		30,     // +00:00:30 (sub-minute LMT)
		59,     // +00:00:59
		3600,   // +01:00
		7200,   // +02:00
		19837,  // +05:30:37 (sub-minute LMT)
		46800,  // +13:00 (Pacific/Apia post-skip)
		50400,  // +14:00
		82800,  // +23:00
	}
	pickOffset := func(v byte) datetime.ExactOffsetSec {
		off, ok := datetime.NewExactOffsetSec(offsetPool[int(v)%len(offsetPool)])
		if !ok {
			return 0
		}
		return off
	}

	var transitions []synthZoneTransition
	var initial datetime.ExactOffsetSec
	addTr := func(when int64, off datetime.ExactOffsetSec, isDST bool) {
		prev := initial
		if len(transitions) > 0 {
			if when <= transitions[len(transitions)-1].when {
				when = transitions[len(transitions)-1].when + 1
			}
			prev = transitions[len(transitions)-1].offset
		}
		if off == prev {
			return
		}
		transitions = append(transitions, synthZoneTransition{
			when:   when,
			offset: off,
			isDST:  isDST,
		})
	}

	switch b(0) % 5 {
	case 0:
		// Ambiguous fall-back overlap (autumn DST or multi-hour backward jump).
		initial = pickOffset(b(1))
		jumpHours := 1 + int(b(2)%6)
		afterRaw := int(initial) - jumpHours*3600
		after, ok := datetime.NewExactOffsetSec(afterRaw)
		if !ok {
			initial, _ = datetime.NewExactOffsetSec(3600)
			after = 0
		}
		addTr(baseSec+int64(b(3))*300, after, false)
	case 1:
		// >24h forward skip (Pacific/Apia-style +24h to +46h jump).
		initial = pickOffset(b(1) % 3)   // -23h, -14h, or -11h
		after := pickOffset(14 + b(2)%3) // +13h, +14h, or +23h
		addTr(baseSec+int64(b(3))*300, after, false)
	case 2:
		// Double transition in one local day (including right before/at midnight StartOfDay).
		initial = pickOffset(b(1))
		o1 := pickOffset(b(2))
		o2 := pickOffset(b(3))
		t1 := baseSec + int64(b(4)%24)*3600 - int64(initial)
		t2 := t1 + 60 + int64(b(5)%12)*1800
		addTr(t1, o1, true)
		addTr(t2, o2, false)
	case 3:
		// Sub-minute historical LMT offsets with rapid transitions.
		lmt := []int{-52, -1, 0, 30, 59, -3541, 19837}
		initial, _ = datetime.NewExactOffsetSec(lmt[int(b(1))%len(lmt)])
		cur := baseSec
		for i := range 3 {
			cur += 30 + int64(b(2+i))*600
			off, _ := datetime.NewExactOffsetSec(lmt[int(b(5+i))%len(lmt)])
			addTr(cur, off, i%2 == 1)
		}
	case 4:
		// General multi-transition sequence (1..5 transitions over a few days).
		initial = pickOffset(b(1))
		n := 1 + int(b(2)%5)
		cur := baseSec
		for i := range n {
			cur += 60 + int64(b(3+i*2))*1800
			off := pickOffset(b(4 + i*2))
			addTr(cur, off, i%2 == 1)
		}
	}

	return &synthZone{
		initial:     initial,
		transitions: transitions,
	}, baseSec
}

func assertRangeError(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: got nil error, want RangeError", label)
		return
	}
	var te *temporal.Error
	if !errors.As(err, &te) || te.Kind != temporal.RangeError {
		t.Errorf("%s: got error %v, want *temporal.Error(RangeError)", label, err)
	}
}

func FuzzTemporalZonedTransitions(f *testing.F) {
	f.Add([]byte{0, 12, 1, 24, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, int32(0), int32(3600))
	f.Add([]byte{1, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, int32(-3600), int32(90000))
	f.Add([]byte{2, 4, 11, 3, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0}, int32(-1800), int32(86400))
	f.Add([]byte{3, 0, 1, 2, 3, 4, 5, 6, 0, 0, 0, 0, 0, 0}, int32(-120), int32(7200))
	f.Add([]byte{4, 0, 4, 1, 16, 2, 0, 3, 15, 4, 1, 5, 14, 0}, int32(-86400), int32(259200))
	f.Add([]byte("1X0\x130\x13208"), int32(-3600), int32(90048))

	f.Fuzz(func(t *testing.T, cfg []byte, rel1, rel2 int32) {
		if len(cfg) > 64 {
			return
		}
		sz, anchorSec := buildAdversarialZone(cfg)
		tz := temporal.NamedTimeZone("Synth/Adversarial", sz)

		// Clamp relative offsets to +-10 days around the transition anchor.
		const maxRel int64 = 10 * 86400
		clampRel := func(v int32) int64 {
			x := int64(v) % maxRel
			return anchorSec + x
		}
		sec1, sec2 := clampRel(rel1), clampRel(rel2)
		ns1 := temporal.Mul64(sec1, temporal.NsPerSecond)
		ns2 := temporal.Mul64(sec2, temporal.NsPerSecond)

		dt1 := tz.ISODateTimeFor(ns1)
		dt2 := tz.ISODateTimeFor(ns2)

		// 1. Disambiguation invariants on dt1 and on wall-clock times near every transition.
		probeDTs := []temporal.ISODateTime{dt1, dt2}
		for _, tr := range sz.transitions {
			beforeNS := temporal.Mul64(tr.when-1, temporal.NsPerSecond)
			atNS := temporal.Mul64(tr.when, temporal.NsPerSecond)
			probeDTs = append(probeDTs,
				tz.ISODateTimeFor(beforeNS),
				tz.ISODateTimeFor(atNS),
				temporal.ISODateTime{Date: tz.ISODateTimeFor(atNS).Date},
			)
			// Midpoint wall-clock time between before and after (hits gaps and overlaps).
			midLocal := tr.when + (int64(sz.OffsetSeconds(tr.when-1))+int64(tr.offset))/2
			midDT := temporal.UTC.ISODateTimeFor(temporal.Mul64(midLocal, temporal.NsPerSecond))
			probeDTs = append(probeDTs, midDT)
		}

		// Check whether the zone has transitions in opposite directions (a forward jump
		// followed by a backward jump can make an earlier wall-clock time occur
		// chronologically after a later wall-clock time), and track the total offset span
		// and cumulative forward shift.
		minOff, maxOff := int64(sz.initial), int64(sz.initial)
		var totalForward int64
		var hasForward, hasBackward bool
		prevOff := int64(sz.initial)
		for _, tr := range sz.transitions {
			off := int64(tr.offset)
			if off < minOff {
				minOff = off
			}
			if off > maxOff {
				maxOff = off
			}
			if off > prevOff {
				hasForward = true
				totalForward += off - prevOff
			} else if off < prevOff {
				hasBackward = true
			}
			prevOff = off
		}
		hasReversing := hasForward && hasBackward

		for _, dt := range probeDTs {
			possible, err := tz.PossibleEpochNanoseconds(dt)
			if err != nil {
				t.Fatalf("PossibleEpochNanoseconds(%+v): %v", dt, err)
			}
			for i, p := range possible {
				if got := tz.ISODateTimeFor(p); got != dt {
					t.Errorf("PossibleEpochNanoseconds(%+v)[%d]=%v round-tripped to %+v", dt, i, p, got)
				}
				if i > 0 && possible[i-1].Cmp(p) >= 0 {
					t.Errorf("PossibleEpochNanoseconds(%+v) not strictly ascending: %v >= %v", dt, possible[i-1], p)
				}
			}

			comp, errComp := tz.EpochNanosecondsFor(dt, temporal.DisambiguationCompatible)
			early, errEarly := tz.EpochNanosecondsFor(dt, temporal.DisambiguationEarlier)
			later, errLater := tz.EpochNanosecondsFor(dt, temporal.DisambiguationLater)
			rej, errRej := tz.EpochNanosecondsFor(dt, temporal.DisambiguationReject)

			switch len(possible) {
			case 1:
				want := possible[0]
				if errComp != nil || comp.Cmp(want) != 0 {
					t.Errorf("unambiguous %+v: compatible=(%v,%v), want %v", dt, comp, errComp, want)
				}
				if errEarly != nil || early.Cmp(want) != 0 {
					t.Errorf("unambiguous %+v: earlier=(%v,%v), want %v", dt, early, errEarly, want)
				}
				if errLater != nil || later.Cmp(want) != 0 {
					t.Errorf("unambiguous %+v: later=(%v,%v), want %v", dt, later, errLater, want)
				}
				if errRej != nil || rej.Cmp(want) != 0 {
					t.Errorf("unambiguous %+v: reject=(%v,%v), want %v", dt, rej, errRej, want)
				}
			case 0:
				assertRangeError(t, "gap reject", errRej)
				if errComp != nil || errLater != nil {
					t.Errorf("gap %+v: compatible=%v later=%v, want nil errors", dt, errComp, errLater)
				} else if comp.Cmp(later) != 0 {
					t.Errorf("gap %+v: compatible=%v != later=%v", dt, comp, later)
				}
				if errEarly != nil {
					t.Errorf("gap %+v: earlier err=%v", dt, errEarly)
				} else if errLater == nil && !hasReversing && early.Cmp(later) >= 0 {
					t.Errorf("gap %+v: earlier=%v >= later=%v", dt, early, later)
				}
			default:
				assertRangeError(t, "overlap reject", errRej)
				if errComp != nil || comp.Cmp(possible[0]) != 0 {
					t.Errorf("overlap %+v: compatible=(%v,%v), want %v", dt, comp, errComp, possible[0])
				}
				if errEarly != nil || early.Cmp(possible[0]) != 0 {
					t.Errorf("overlap %+v: earlier=(%v,%v), want %v", dt, early, errEarly, possible[0])
				}
				if errLater != nil || later.Cmp(possible[len(possible)-1]) != 0 {
					t.Errorf("overlap %+v: later=(%v,%v), want %v", dt, later, errLater, possible[len(possible)-1])
				}
			}
		}

		// 2. StartOfDay and HoursInDay invariants.
		d := dt1.Date
		sod, err := tz.StartOfDay(d)
		if err != nil {
			t.Fatalf("StartOfDay(%+v): %v", d, err)
		}
		sodDT := tz.ISODateTimeFor(sod)
		if temporal.CompareISODate(sodDT.Date, d) < 0 {
			t.Errorf("StartOfDay(%+v) = %v has date %+v < %+v", d, sod, sodDT.Date, d)
		}
		midnightPossible, err := tz.PossibleEpochNanoseconds(temporal.ISODateTime{Date: d})
		if err != nil {
			t.Fatalf("PossibleEpochNanoseconds(midnight %+v): %v", d, err)
		}
		if len(midnightPossible) > 0 {
			if sod.Cmp(midnightPossible[0]) != 0 {
				t.Errorf("StartOfDay(%+v) = %v != first midnight %v", d, sod, midnightPossible[0])
			}
		} else {
			// Midnight was skipped: StartOfDay must land on a forward transition instant.
			offBefore := tz.OffsetNanosecondsFor(sod.Sub(temporal.I128(1)))
			offAt := tz.OffsetNanosecondsFor(sod)
			if offAt <= offBefore {
				t.Errorf("StartOfDay(%+v) in gap landed on non-forward instant %v (before=%d, at=%d)", d, sod, offBefore, offAt)
			}
		}

		nextDay := temporal.AddDaysToISODate(d, 1)
		nextSod, err := tz.StartOfDay(nextDay)
		if err != nil {
			t.Fatalf("StartOfDay(nextDay %+v): %v", nextDay, err)
		}
		if nextSod.Cmp(sod) > 0 {
			totalHours, err := temporal.DifferenceZonedDateTimeWithTotal(sod, nextSod, tz, "iso8601", temporal.UnitHour)
			if err != nil {
				t.Errorf("DifferenceZonedDateTimeWithTotal(HoursInDay): %v", err)
			} else {
				wantHours := temporal.DivToFloat64(nextSod.Sub(sod), temporal.I128(temporal.NsPerHour))
				if math.Abs(totalHours-wantHours) > 1e-9 {
					t.Errorf("HoursInDay(%+v): DifferenceZonedDateTimeWithTotal=%v != %v", d, totalHours, wantHours)
				}
			}
		}

		// 3. WithPlainTime invariant.
		wptTime := temporal.Time{
			Hour:   int(dt2.Time.Hour),
			Minute: int(dt2.Time.Minute),
			Second: int(dt2.Time.Second),
		}
		wptDT := temporal.ISODateTime{Date: dt1.Date, Time: wptTime}
		wptNS, err := tz.EpochNanosecondsFor(wptDT, temporal.DisambiguationCompatible)
		if err != nil {
			t.Errorf("WithPlainTime(%+v): %v", wptDT, err)
		} else {
			wptPoss, _ := tz.PossibleEpochNanoseconds(wptDT)
			if len(wptPoss) > 0 && tz.ISODateTimeFor(wptNS) != wptDT {
				t.Errorf("WithPlainTime(%+v) -> %v round-tripped to %+v", wptDT, wptNS, tz.ISODateTimeFor(wptNS))
			}
		}

		// 4. Until / Since / Add / Subtract algebraic round-trip invariants.
		// DifferenceZonedDateTime allows at most maxCorrection = 2 days of local-date
		// adjustment before returning RangeError ("the time zone has inconsistent offsets").
		// When the total offset span exceeds 24h, or when reversing transitions allow
		// compatible gap shifts to push the effective offset delta past 24h, exhausting
		// maxCorrection is valid per specification.
		canExhaustCorrection := maxOff-minOff > 86400 || (hasReversing && maxOff-minOff+totalForward > 86400)
		for _, largest := range []temporal.Unit{temporal.UnitHour, temporal.UnitDay, temporal.UnitMonth, temporal.UnitYear} {
			dur, err := temporal.DifferenceZonedDateTimeWithRounding(
				ns1, ns2, tz, "iso8601", largest, 1, temporal.UnitNanosecond, temporal.RoundTrunc,
			)
			if err != nil {
				if canExhaustCorrection && largest != temporal.UnitHour {
					assertRangeError(t, "DifferenceZonedDateTimeWithRounding extreme jump", err)
					continue
				}
				t.Errorf("DifferenceZonedDateTimeWithRounding(%v, %v, %v): %v", ns1, ns2, largest, err)
				continue
			}
			rebuilt, err := temporal.AddZonedDateTime(ns1, tz, "iso8601", dur, temporal.OverflowConstrain)
			if err != nil {
				t.Errorf("AddZonedDateTime(%v, until=%+v, largest=%v): %v", ns1, dur, largest, err)
				continue
			}
			if rebuilt.Cmp(ns2) != 0 {
				t.Errorf("AddZonedDateTime(ns1, Until(ns1, ns2, %v)) = %v != ns2 (%v); dur=%+v", largest, rebuilt, ns2, dur)
			}
		}

		// Pure time duration Add + Subtract exact inverse.
		timeDelta := ns2.Sub(ns1)
		added, err := temporal.AddZonedDateTime(ns1, tz, "iso8601", temporal.InternalDuration{Time: timeDelta}, temporal.OverflowConstrain)
		if err != nil || added.Cmp(ns2) != 0 {
			t.Errorf("AddZonedDateTime(ns1, timeDelta) = (%v, %v), want %v", added, err, ns2)
		}
		subbed, err := temporal.AddZonedDateTime(added, tz, "iso8601", temporal.InternalDuration{Time: timeDelta.Neg()}, temporal.OverflowConstrain)
		if err != nil || subbed.Cmp(ns1) != 0 {
			t.Errorf("AddZonedDateTime(added, -timeDelta) = (%v, %v), want %v", subbed, err, ns1)
		}

		// 5. Transition(ns, true/false) invariants.
		if nextTr, ok := tz.Transition(ns1, true); ok {
			if nextTr.Cmp(ns1) <= 0 {
				t.Errorf("Transition(%v, true) = %v <= ns1", ns1, nextTr)
			}
			if tz.OffsetNanosecondsFor(nextTr) == tz.OffsetNanosecondsFor(nextTr.Sub(temporal.I128(1))) {
				t.Errorf("Transition(%v, true) = %v did not change offset", ns1, nextTr)
			}
		}
		if prevTr, ok := tz.Transition(ns1, false); ok {
			if prevTr.Cmp(ns1) >= 0 {
				t.Errorf("Transition(%v, false) = %v >= ns1", ns1, prevTr)
			}
			if tz.OffsetNanosecondsFor(prevTr) == tz.OffsetNanosecondsFor(prevTr.Sub(temporal.I128(1))) {
				t.Errorf("Transition(%v, false) = %v did not change offset", ns1, prevTr)
			}
		}
	})
}

func TestDifferenceZonedDateTimeSingleExtremeJump(t *testing.T) {
	// A single +46h forward offset jump (-23:00 -> +23:00) skips nearly two full
	// local days, which exceeds TC39 DifferenceZonedDateTime's maxCorrection = 2 bound.
	initOff, _ := datetime.NewExactOffsetSec(-82800) // -23:00
	afterOff, _ := datetime.NewExactOffsetSec(82800) // +23:00
	const transSec int64 = 1717200000                // 2024-06-01T00:00:00Z
	sz := &synthZone{
		initial: initOff,
		transitions: []synthZoneTransition{
			{
				when:   transSec,
				offset: afterOff,
				isDST:  false,
			},
		},
	}
	tz := temporal.NamedTimeZone("Synth/ExtremeJump", sz)

	// The skipped gap is [2024-05-31 01:00, 2024-06-01 23:00).
	// ns1 is 2024-05-30 22:00 (-23:00) and ns2 is 2024-06-02 00:30 (+23:00):
	// end.Time < start.Time starts correction at 1, and both 2024-06-01 22:00
	// and 2024-05-31 22:00 fall inside the 46-hour gap and disambiguate past ns2.
	ns1 := temporal.Mul64(transSec-3*3600, temporal.NsPerSecond)
	ns2 := temporal.Mul64(transSec+5400, temporal.NsPerSecond)

	// Time-only (largestUnit = hour) succeeds without day correction.
	dur, err := temporal.DifferenceZonedDateTimeWithRounding(
		ns1, ns2, tz, "iso8601", temporal.UnitHour, 1, temporal.UnitNanosecond, temporal.RoundTrunc,
	)
	if err != nil {
		t.Errorf("UnitHour: unexpected error: %v", err)
	} else {
		rebuilt, err := temporal.AddZonedDateTime(ns1, tz, "iso8601", dur, temporal.OverflowConstrain)
		if err != nil || rebuilt.Cmp(ns2) != 0 {
			t.Errorf("UnitHour round-trip = (%v, %v), want %v", rebuilt, err, ns2)
		}
	}

	// Day-based difference across a >24h gap exceeding maxCorrection = 2 returns RangeError.
	_, err = temporal.DifferenceZonedDateTimeWithRounding(
		ns1, ns2, tz, "iso8601", temporal.UnitDay, 1, temporal.UnitNanosecond, temporal.RoundTrunc,
	)
	assertRangeError(t, "UnitDay single +46h jump", err)
}

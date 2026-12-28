// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package datetime_test

import (
	"math"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/datetime"
)

func TestExactOffsetSec(t *testing.T) {
	for _, tc := range []struct {
		sec      int
		wantOK   bool
		wantMins datetime.MinuteOffset
	}{
		{
			sec:      0,
			wantOK:   true,
			wantMins: 0,
		},
		{
			sec:      -59,
			wantOK:   true,
			wantMins: 0,
		},
		{
			sec:      -60,
			wantOK:   true,
			wantMins: -1,
		},
		{
			sec:      86369,
			wantOK:   true,
			wantMins: 1439,
		},
		{
			sec:      -86369,
			wantOK:   true,
			wantMins: -1439,
		},
		{
			sec:    86370,
			wantOK: false,
		},
		{
			sec:    -86370,
			wantOK: false,
		},
	} {
		got, ok := datetime.NewExactOffsetSec(tc.sec)
		if ok != tc.wantOK {
			t.Errorf("NewExactOffsetSec(%d) ok = %v, want %v", tc.sec, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if got.Seconds() != tc.sec {
			t.Errorf("NewExactOffsetSec(%d).Seconds() = %d", tc.sec, got.Seconds())
		}
		if mins := got.TruncateToMinutes(); mins != tc.wantMins {
			t.Errorf("NewExactOffsetSec(%d).TruncateToMinutes() = %d, want %d", tc.sec, mins, tc.wantMins)
		}
	}
}

func TestMinuteOffset(t *testing.T) {
	for _, tc := range []struct {
		sec     int
		wantOK  bool
		wantMin int
		wantGMT string
	}{
		{
			sec:     -59,
			wantOK:  true,
			wantMin: 0,
			wantGMT: "+0000",
		},
		{
			sec:     -60,
			wantOK:  true,
			wantMin: -1,
			wantGMT: "-0001",
		},
		{
			sec:     86399,
			wantOK:  true,
			wantMin: 1439,
			wantGMT: "+2359",
		},
		{
			sec:     -86399,
			wantOK:  true,
			wantMin: -1439,
			wantGMT: "-2359",
		},
		{
			sec:    86400,
			wantOK: false,
		},
		{
			sec:    -86400,
			wantOK: false,
		},
	} {
		got, ok := datetime.MinuteOffsetFromSeconds(tc.sec)
		if ok != tc.wantOK {
			t.Errorf("MinuteOffsetFromSeconds(%d) ok = %v, want %v", tc.sec, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if got.Minutes() != tc.wantMin {
			t.Errorf("MinuteOffsetFromSeconds(%d).Minutes() = %d, want %d", tc.sec, got.Minutes(), tc.wantMin)
		}
		if gmt := string(got.AppendGMT(nil)); gmt != tc.wantGMT {
			t.Errorf("MinuteOffset(%d).AppendGMT = %q, want %q", got, gmt, tc.wantGMT)
		}
	}

	for _, ms := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 86400000, -86400000} {
		if _, ok := datetime.MinuteOffsetFromMilliseconds(ms); ok {
			t.Errorf("MinuteOffsetFromMilliseconds(%v) ok = true, want false", ms)
		}
	}
	if got, ok := datetime.MinuteOffsetFromMilliseconds(-59999); !ok || got != 0 {
		t.Errorf("MinuteOffsetFromMilliseconds(-59999) = (%d, %v), want (0, true)", got, ok)
	}
	if got, ok := datetime.MinuteOffsetFromMillisecondsInt64(-60000); !ok || got != -1 {
		t.Errorf("MinuteOffsetFromMillisecondsInt64(-60000) = (%d, %v), want (-1, true)", got, ok)
	}
}

func TestExactOffsetMs(t *testing.T) {
	for _, tc := range []struct {
		ms        int64
		wantOK    bool
		wantNeg   bool
		wantMin   datetime.MinuteOffset
		wantSec   datetime.ExactOffsetSec
		wantSecOK bool
		wantGMT   string
	}{
		{
			ms:        0,
			wantOK:    true,
			wantNeg:   false,
			wantMin:   0,
			wantSec:   0,
			wantSecOK: true,
			wantGMT:   "+0000",
		},
		{
			ms:        -1,
			wantOK:    true,
			wantNeg:   true,
			wantMin:   0,
			wantSec:   0,
			wantSecOK: true,
			wantGMT:   "-0000",
		},
		{
			ms:        -500,
			wantOK:    true,
			wantNeg:   true,
			wantMin:   0,
			wantSec:   0,
			wantSecOK: true,
			wantGMT:   "-0000",
		},
		{
			ms:        -52000,
			wantOK:    true,
			wantNeg:   true,
			wantMin:   0,
			wantSec:   -52,
			wantSecOK: true,
			wantGMT:   "-0000",
		},
		{
			ms:        -17762500,
			wantOK:    true,
			wantNeg:   true,
			wantMin:   -296,
			wantSec:   -17762,
			wantSecOK: true,
			wantGMT:   "-0456",
		},
		{
			ms:        86399999,
			wantOK:    true,
			wantNeg:   false,
			wantMin:   1439,
			wantSecOK: false,
			wantGMT:   "+2359",
		},
		{
			ms:     86400000,
			wantOK: false,
		},
		{
			ms:     -86400000,
			wantOK: false,
		},
	} {
		got, ok := datetime.NewExactOffsetMs(tc.ms)
		if ok != tc.wantOK {
			t.Errorf("NewExactOffsetMs(%d) ok = %v, want %v", tc.ms, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if got.Int64() != tc.ms || got.Milliseconds() != float64(tc.ms) {
			t.Errorf("NewExactOffsetMs(%d) = (%d, %v)", tc.ms, got.Int64(), got.Milliseconds())
		}
		if got.IsNegative() != tc.wantNeg {
			t.Errorf("ExactOffsetMs(%d).IsNegative() = %v, want %v", tc.ms, got.IsNegative(), tc.wantNeg)
		}
		if got.TruncateToMinutes() != tc.wantMin {
			t.Errorf("ExactOffsetMs(%d).TruncateToMinutes() = %d, want %d", tc.ms, got.TruncateToMinutes(), tc.wantMin)
		}
		sec, secOK := got.TruncateToSeconds()
		if secOK != tc.wantSecOK || (secOK && sec != tc.wantSec) {
			t.Errorf("ExactOffsetMs(%d).TruncateToSeconds() = (%d, %v), want (%d, %v)", tc.ms, sec, secOK, tc.wantSec, tc.wantSecOK)
		}
		if gmt := string(got.AppendGMT(nil)); gmt != tc.wantGMT {
			t.Errorf("ExactOffsetMs(%d).AppendGMT = %q, want %q", tc.ms, gmt, tc.wantGMT)
		}
	}

	for _, f := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 0.5, -0.5, 86400000, -86400000} {
		if _, ok := datetime.ExactOffsetMsFromFloat(f); ok {
			t.Errorf("ExactOffsetMsFromFloat(%v) ok = true, want false", f)
		}
	}
	if got, ok := datetime.ExactOffsetMsFromFloat(-500); !ok || got != -500 {
		t.Errorf("ExactOffsetMsFromFloat(-500) = (%d, %v), want (-500, true)", got, ok)
	}
	if sec, ok := datetime.NewExactOffsetSec(-52); !ok || sec.ExactOffsetMs() != -52000 {
		t.Errorf("ExactOffsetSec(-52).ExactOffsetMs() = %d, want -52000", sec.ExactOffsetMs())
	}
	if minOff, ok := datetime.NewMinuteOffset(-296); !ok || minOff.ExactOffsetMs() != -17760000 {
		t.Errorf("MinuteOffset(-296).ExactOffsetMs() = %d, want -17760000", minOff.ExactOffsetMs())
	}
}

func TestAppendGMTMillisecondsOutOfRange(t *testing.T) {
	for _, tc := range []struct {
		offset float64
		want   string
	}{
		{
			offset: -52000,
			want:   "23:59:08 GMT-0000",
		},
		{
			offset: -86400000,
			want:   "00:00:00 GMT+0000",
		},
		{
			offset: 86400000,
			want:   "00:00:00 GMT+0000",
		},
		{
			offset: math.Inf(-1),
			want:   "GMT+0000",
		},
		{
			offset: math.NaN(),
			want:   "GMT+0000",
		},
	} {
		got := datetime.TimeString(nil, 0, tc.offset, "")
		if tc.offset == -52000 || tc.offset == -86400000 || tc.offset == 86400000 {
			if got != tc.want {
				t.Errorf("TimeString(0, %v, \"\") = %q, want %q", tc.offset, got, tc.want)
			}
			continue
		}
		if len(got) < len(tc.want) || got[len(got)-len(tc.want):] != tc.want {
			t.Errorf("TimeString(0, %v, \"\") = %q, want suffix %q", tc.offset, got, tc.want)
		}
	}
}

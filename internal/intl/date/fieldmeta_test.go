// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package date_test

import (
	"testing"

	"github.com/hajimehoshi/ekuma/internal/intl/date"
)

func TestFieldInSkeletonCalDate(t *testing.T) {
	for _, skel := range []string{"d", "E", "c", "e", "D", "F", "g"} {
		if !date.FieldInSkeletonForTest(date.CalDateFieldForTest, skel) {
			t.Errorf("fieldInSkeleton(calDate, %q) = false, want true", skel)
		}
	}
	for _, skel := range []string{"y", "M", "H", "z"} {
		if date.FieldInSkeletonForTest(date.CalDateFieldForTest, skel) {
			t.Errorf("fieldInSkeleton(calDate, %q) = true, want false", skel)
		}
	}
}

func TestAdjustWidthsEquivalents(t *testing.T) {
	cases := []struct {
		name  string
		input string
		best  string
		pat   string
		want  string
	}{
		{
			name:  "standalone-month-L",
			input: "MMMM",
			best:  "MMM",
			pat:   "LLL – LLL",
			want:  "LLLL – LLLL",
		},
		{
			name:  "standalone-weekday-c",
			input: "EEEE",
			best:  "EEE",
			pat:   "ccc – ccc",
			want:  "cccc – cccc",
		},
		{
			name:  "local-weekday-e",
			input: "EEEE",
			best:  "EEE",
			pat:   "eee – eee",
			want:  "eeee – eeee",
		},
		{
			name:  "standalone-quarter-q",
			input: "QQQQ",
			best:  "QQQ",
			pat:   "qqq – qqq",
			want:  "qqqq – qqqq",
		},
		{
			name:  "week-year-Y",
			input: "yyyy",
			best:  "yy",
			pat:   "YY – YY",
			want:  "YYYY – YYYY",
		},
		{
			name:  "extended-year-u",
			input: "yyyy",
			best:  "yy",
			pat:   "uu – uu",
			want:  "uuuu – uuuu",
		},
	}
	for _, tc := range cases {
		if got := date.AdjustWidthsForTest(tc.input, tc.best, tc.pat, 1); got != tc.want {
			t.Errorf("%s: adjustWidths(%q, %q, %q) = %q, want %q", tc.name, tc.input, tc.best, tc.pat, got, tc.want)
		}
	}
}

func TestComponentsResolvedOptionKeys(t *testing.T) {
	cases := []struct {
		pat  string
		want date.Components
	}{
		{
			pat:  "e",
			want: date.Components{},
		},
		{
			pat:  "ee",
			want: date.Components{},
		},
		{
			pat: "eee",
			want: date.Components{
				Weekday: "short",
			},
		},
		{
			pat: "eeee",
			want: date.Components{
				Weekday: "long",
			},
		},
		{
			pat: "eeeee",
			want: date.Components{
				Weekday: "narrow",
			},
		},
		{
			pat: "V",
			want: date.Components{
				TimeZoneName: "shortGeneric",
			},
		},
		{
			pat: "VVVV",
			want: date.Components{
				TimeZoneName: "longGeneric",
			},
		},
		{
			pat: "Z",
			want: date.Components{
				TimeZoneName: "shortOffset",
			},
		},
		{
			pat: "ZZZZ",
			want: date.Components{
				TimeZoneName: "longOffset",
			},
		},
	}
	for _, tc := range cases {
		if got := date.ComponentsOfPatternForTest(tc.pat); got != tc.want {
			t.Errorf("Components(%q) = %+v, want %+v", tc.pat, got, tc.want)
		}
	}
}

func TestHasTimeFieldExcludesZones(t *testing.T) {
	if date.HasTimeFieldForTest("zZOvVxX") {
		t.Error("hasTimeField(\"zZOvVxX\") = true, want false")
	}
	if !date.HasTimeFieldForTest("zH") {
		t.Error("hasTimeField(\"zH\") = false, want true")
	}
}

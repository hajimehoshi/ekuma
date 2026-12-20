// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package date

import "github.com/hajimehoshi/ekuma/internal/temporal"

// Pattern returns the pattern of f.
func (f *Format) Pattern() string {
	return f.items.String()
}

// FormatPattern formats t (Unix milliseconds) directly with the LDML pattern pat.
func FormatPattern(l, cal, nu, pat string, tz temporal.TimeZone, t int64) string {
	tag := parseLocale(l).WithKeyword("nu", nu)
	p := parsePattern(pat)
	f := newFormat(tag, cal, p)
	f.numbers = f.patternNumbers(p)
	return NewFormatter(f, nu, tz).FormatLocaleText(t)
}

// CalDateFieldForTest is calDate for tests.
const CalDateFieldForTest = calDate

// FieldInSkeletonForTest exposes fieldInSkeleton for tests.
func FieldInSkeletonForTest(field int, s string) bool {
	return fieldInSkeleton(field, s)
}

// HasTimeFieldForTest exposes hasTimeField for tests.
func HasTimeFieldForTest(s string) bool {
	return hasTimeField(s)
}

// AdjustWidthsForTest exposes adjustWidths for tests.
func AdjustWidthsForTest(input, best, pat string, diff int) string {
	return adjustWidths(input, best, parsePattern(pat), diff).String()
}

// ComponentsOfPatternForTest returns Components resolved from a raw LDML pattern.
func ComponentsOfPatternForTest(pat string) Components {
	f := newFormat(parseLocale("en"), "gregory", parsePattern(pat))
	return f.Components()
}

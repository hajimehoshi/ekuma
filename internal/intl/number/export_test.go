// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package number

import (
	"math"
	"unsafe"

	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

const (
	MaxPartSlice      = maxPartSlice
	MaxRangePartSlice = maxRangePartSlice
	RangePartSize     = unsafe.Sizeof(rangePart{})
)

func (d Decimal) Coefficient() string {
	return d.digits.Str
}

func (f *Formatter) DigitParts(s string) []Part {
	parts, _ := f.digitParts(nil, wtf8.NewBackedString(nil, s, len(s)), false, math.MaxInt, math.MaxInt)
	return parts
}

var ParseExponent = parseExponent

func DecimalFromAdjusted(digits string, exp, adj int64) Decimal {
	return decimalFromAdjusted(wtf8.OwnedBackedString(digits), exp, adj)
}

func (pf *PluralFormatter) Format(x Decimal) (string, int) {
	return pf.format(x)
}

// Neg reports whether d is negative, negative zero or negative infinity.
func (d Decimal) Neg() bool {
	return d.neg
}

var String = partsString

var PartsEqualForTest = partsEqual

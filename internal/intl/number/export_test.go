// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package number

var (
	ParseExponent       = parseExponent
	DecimalFromAdjusted = decimalFromAdjusted
)

func (pf *PluralFormatter) Format(x Decimal) (string, int) {
	return pf.format(x)
}

// Neg reports whether d is negative, negative zero or negative infinity.
func (d Decimal) Neg() bool {
	return d.neg
}

var String = partsString

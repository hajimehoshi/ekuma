// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package number

var (
	ParseExponent       = parseExponent
	DecimalFromAdjusted = decimalFromAdjusted
)

func (pf *PluralFormatter) FormatWithIdentity(x Decimal) (string, int, PluralIdentity) {
	return pf.formatWithIdentity(x)
}

func (pf *PluralFormatter) Format(x Decimal) (string, int) {
	return pf.format(x)
}

// Neg reports whether d is negative, negative zero or negative infinity.
func (d Decimal) Neg() bool {
	return d.neg
}

func (f *Formatter) FormatToString(x Decimal, poll func()) string {
	return f.formatToString(x, poll)
}

func (f *Formatter) FormatRange(x, y Decimal, poll func()) []rangePart {
	return f.formatRange(x, y, poll)
}

var StringPolled = stringPolled

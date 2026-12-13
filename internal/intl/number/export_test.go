// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package number

import "github.com/hajimehoshi/ekuma/internal/poll"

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

func (f *Formatter) FormatToString(poller poll.Poller, x Decimal) string {
	return f.formatToString(poller, x)
}

func (f *Formatter) FormatRange(poller poll.Poller, x, y Decimal) []rangePart {
	return f.formatRange(poller, x, y)
}

var String = stringPolled

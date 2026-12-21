// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Numeric collation orders decimal digits after the dollar sign and before non-decimal zero characters"
---*/

const decimals = ["0", "00", "1", "100", "٠"];
const zeros = ["〇", "⓪", "⓿", "⁰", "₀", "↉"];
for (const locale of ["en", "ja", "cs-u-co-search"]) {
	const c = new Intl.Collator(locale, {numeric: true});
	for (const digit of decimals) {
		assert.sameValue(c.compare("$", digit) < 0, true, locale);
		for (const zero of zeros) {
			assert.sameValue(c.compare(digit, zero) < 0, true, locale);
		}
	}
}

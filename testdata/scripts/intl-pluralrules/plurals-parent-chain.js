// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Intl.PluralRules uses the standalone CLDR plurals parent chain instead of general ParentLocales"
---*/

// hi-Latn inherits Hindi plural rules rather than en-IN.
for (const tag of ["hi-Latn", "hi-Latn-IN"]) {
	const card = new Intl.PluralRules(tag, {type: "cardinal"});
	assert.sameValue(card.select(0), "one", tag + " cardinal 0");
	assert.sameValue(card.selectRange(0, 1), "one", tag + " range 0..1");

	const ord = new Intl.PluralRules(tag, {type: "ordinal"});
	assert.sameValue(ord.select(3), "two", tag + " ordinal 3");
	assert.sameValue(ord.select(4), "few", tag + " ordinal 4");
}

// pt-* regional locales other than pt-PT inherit pt rather than pt-PT.
for (const tag of ["pt-AO", "pt-MZ", "pt-MO"]) {
	const card = new Intl.PluralRules(tag, {type: "cardinal"});
	assert.sameValue(card.select(0), "one", tag + " cardinal 0");
	assert.sameValue(card.selectRange(0, 0), "one", tag + " range 0..0");
}

const ptPT = new Intl.PluralRules("pt-PT", {type: "cardinal"});
assert.sameValue(ptPT.select(0), "other", "pt-PT cardinal 0");
assert.sameValue(ptPT.selectRange(0, 0), "other", "pt-PT range 0..0");

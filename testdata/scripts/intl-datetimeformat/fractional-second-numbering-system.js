// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Fractional seconds honor numbering system overrides in dates and ranges"
---*/

const options = {minute: "numeric", second: "numeric", fractionalSecondDigits: 3, timeZone: "UTC"};
// Warm both default numbering systems before requesting overrides.
new Intl.DateTimeFormat("en", options).format(123);
new Intl.DateTimeFormat("ar-EG", options).format(123);

function checkParts(actual, expected) {
	assert.sameValue(actual.length, expected.length);
	for (let i = 0; i < expected.length; i++) {
		assert.compareArray(Object.keys(actual[i]), Object.keys(expected[i]));
		for (const key of Object.keys(expected[i])) {
			assert.sameValue(actual[i][key], expected[i][key], key);
		}
	}
}

for (const [locale, numberingSystem, tag, expected] of [
	["en", "arab", "en-u-nu-arab", "٠٠:٠٠٫١٢٣"],
	["ar-EG", "latn", "ar-EG-u-nu-latn", "00:00.123"],
	["en-u-nu-arab", "latn", "en-u-nu-latn", "00:00.123"],
]) {
	const override = {numberingSystem, ...options};
	const fromOption = new Intl.DateTimeFormat(locale, override);
	const fromTag = new Intl.DateTimeFormat(tag, options);
	assert.sameValue(fromOption.format(123), expected);
	assert.sameValue(fromTag.format(123), expected);
	checkParts(fromOption.formatToParts(123), fromTag.formatToParts(123));
	assert.sameValue(fromOption.formatRange(123, 4567), fromTag.formatRange(123, 4567));
	checkParts(fromOption.formatRangeToParts(123, 4567), fromTag.formatRangeToParts(123, 4567));
	assert.sameValue(new Date(123).toLocaleTimeString(locale, override), expected);
}

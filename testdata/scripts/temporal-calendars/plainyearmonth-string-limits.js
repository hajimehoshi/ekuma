// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "PlainYearMonth rejects out-of-range strings for every listed calendar"
---*/

const calendars = [
	"iso8601", "hebrew", "chinese", "dangi", "persian",
	"islamic-civil", "islamic-tbla", "islamic-umalqura",
	"coptic", "ethiopic", "ethioaa", "indian",
];

for (const calendar of calendars) {
	for (const date of ["+275760-10-01", "-271821-03-31"]) {
		const input = date + "[u-ca=" + calendar + "]";
		assert.throws(RangeError, () => Temporal.PlainYearMonth.from(input), input);
	}
}

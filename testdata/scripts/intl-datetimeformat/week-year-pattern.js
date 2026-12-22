// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "the year is the calendar year where the CLDR pattern has a week-based year"
---*/

const year = (format, date) => format.formatToParts(date).find(p => p.type === "year").value;

const german = new Intl.DateTimeFormat("de", {
	weekday: "long",
	era: "short",
	year: "numeric",
	month: "long",
	day: "numeric",
	timeZone: "UTC",
});
assert.sameValue(year(german, Date.UTC(2024, 11, 31)), "2024");
// 1 BC is the year 0.
assert.sameValue(year(german, new Date("0000-06-15T00:00:00Z")), "1");

const buddhist = new Intl.DateTimeFormat("te-u-ca-buddhist", {
	year: "numeric",
	month: "long",
	timeZone: "UTC",
});
const start = Date.UTC(2025, 11, 27);
const end = Date.UTC(2025, 11, 28);
assert.sameValue(year(buddhist, end), "2568");
assert.sameValue(buddhist.formatRangeToParts(start, end).every(p => p.source === "shared"), true);

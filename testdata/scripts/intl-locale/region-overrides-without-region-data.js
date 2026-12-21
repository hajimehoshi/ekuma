// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "A region override takes the calendars, week data and hour cycles of its region; without data of its own, it takes those of the world when the world contains it, and those of the region of the locale otherwise"
---*/

assert.compareArray(new Intl.Locale("th-TH-u-rg-uszzzz").getCalendars(), ["gregory"]);

const uganda = new Intl.Locale("en-US-u-rg-ugzzzz").getWeekInfo();
assert.sameValue(uganda.firstDay, 1);
assert.compareArray(uganda.weekend, [7]);

// The world contains Antarctica, which has week data but no hour cycles of its own.
const antarctica = new Intl.Locale("en-US-u-rg-aqzzzz");
assert.sameValue(antarctica.getWeekInfo().firstDay, 1);
assert.compareArray(antarctica.getWeekInfo().weekend, [6, 7]);
assert.compareArray(antarctica.getHourCycles(), ["h23"]);

// The world contains Outlying Oceania, a macroregion without data of its own.
const qoSuffix = "-u-rg-qozzzz";
assert.compareArray(new Intl.Locale("th-TH" + qoSuffix).getCalendars(), ["gregory"]);
const qoWeek = new Intl.Locale("ar-SA" + qoSuffix).getWeekInfo();
assert.sameValue(qoWeek.firstDay, 1);
assert.compareArray(qoWeek.weekend, [6, 7]);
assert.compareArray(new Intl.Locale("en-US" + qoSuffix).getHourCycles(), ["h23"]);

// The world contains neither the unknown region, a private use code nor an unassigned code.
for (const rg of ["zz", "aa", "ab", "999"]) {
	const suffix = "-u-rg-" + rg + "zzzz";
	assert.compareArray(new Intl.Locale("th-TH" + suffix).getCalendars(), ["buddhist", "gregory"], rg);
	const week = new Intl.Locale("ar-SA" + suffix).getWeekInfo();
	assert.sameValue(week.firstDay, 7, rg);
	assert.compareArray(week.weekend, [5, 6], rg);
	assert.compareArray(new Intl.Locale("en-US" + suffix).getHourCycles(), ["h12"], rg);
}

for (const [tag, cycle] of [
	["ar-EG-u-rg-aqzzzz", "h23"],
	["en-001", "h12"],
	["en-GB-u-rg-001zzzz", "h12"],
	["en-US-u-rg-gbzzzz", "h23"],
	["en-GB-u-rg-uszzzz", "h12"],
	["en-US-u-rg-xzzzzz", "h12"],
]) {
	assert.compareArray(new Intl.Locale(tag).getHourCycles(), [cycle], tag);
}

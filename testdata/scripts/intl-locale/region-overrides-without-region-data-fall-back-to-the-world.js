// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "A region override takes the calendars, week data and hour cycles of its region, and of the world for a region without its own data"
---*/

function assertArray(actual, expected) {
	assert.sameValue(actual.length, expected.length);
	for (let i = 0; i < expected.length; i++) {
		assert.sameValue(actual[i], expected[i]);
	}
}

assertArray(new Intl.Locale("th-TH-u-rg-uszzzz").getCalendars(), ["gregory"]);

const uganda = new Intl.Locale("en-US-u-rg-ugzzzz").getWeekInfo();
assert.sameValue(uganda.firstDay, 1);
assertArray(uganda.weekend, [7]);

const antarctica = new Intl.Locale("en-US-u-rg-aqzzzz");
assert.sameValue(antarctica.getWeekInfo().firstDay, 1);
assertArray(antarctica.getWeekInfo().weekend, [6, 7]);
assertArray(antarctica.getHourCycles(), ["h23"]);

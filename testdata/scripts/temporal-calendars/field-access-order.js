// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Temporal reads calendar and time fields in order for ISO and Gregorian date-times"
---*/

function fieldOrder(calendar, create) {
	const seen = [];
	const bag = new Proxy({year: 2025, month: 6, day: 15, hour: 10, minute: 30, timeZone: "UTC", calendar}, {
		get(target, key, receiver) {
			seen.push(key);
			return Reflect.get(target, key, receiver);
		},
	});
	create(bag);
	return seen;
}

for (const calendar of ["iso8601", "gregory"]) {
	const era = calendar === "gregory" ? ["era", "eraYear"] : [];
	const fields = [
		"calendar", "day", ...era, "hour", "microsecond", "millisecond",
		"minute", "month", "monthCode", "nanosecond",
	];
	assert.compareArray(fieldOrder(calendar, b => Temporal.PlainDateTime.from(b)),
		[...fields, "second", "year"]);
	assert.compareArray(fieldOrder(calendar, b => Temporal.ZonedDateTime.from(b)),
		[...fields, "offset", "second", "timeZone", "year"]);
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Partial dates include changing fields while PlainMonthDay ranges omit reference years"
---*/

function checkText(parts, text) {
	let offset = 0;
	for (const {value} of parts) {
		assert.sameValue(value, text.slice(offset, offset + value.length));
		offset += value.length;
	}
	assert.sameValue(offset, text.length);
}

const start = Date.UTC(2024, 0, 1);
for (const time of [{timeZoneName: "shortOffset"}, {timeZoneName: "longOffset"}, {second: "numeric"}, {dayPeriod: "long"}]) {
	const format = new Intl.DateTimeFormat("en", {day: "numeric", hour: "numeric", timeZone: "UTC", ...time});
	for (const [end, fields] of [
		[start + 43200000, []],
		[Date.UTC(2024, 1, 1), ["month"]],
		[Date.UTC(2025, 5, 1), ["month", "year"]],
		[Date.UTC(-1, 0, 1), ["month", "year", "era"]],
	]) {
		const parts = format.formatRangeToParts(start, end);
		checkText(parts, format.formatRange(start, end));
		if (fields.length === 0) {
			assert.sameValue(parts.some(p => p.type === "day" && p.source === "shared"), true);
		}
		for (const field of fields) {
			for (const source of ["startRange", "endRange"]) {
				assert.sameValue(parts.some(p => p.type === field && p.source === source), true, field);
			}
		}
	}
}

// A weekday does not tell two days apart.
for (const time of [{hour: "numeric"}, {hour: "numeric", minute: "numeric", second: "numeric"}]) {
	const format = new Intl.DateTimeFormat("en", {weekday: "long", hourCycle: "h23", timeZone: "UTC", ...time});
	const parts = format.formatRangeToParts(start, start + 7 * 86400000);
	for (const [source, day] of [["startRange", "1"], ["endRange", "8"]]) {
		assert.sameValue(parts.find(p => p.type === "day" && p.source === source).value, day);
	}
}

const MonthDay = Temporal.PlainMonthDay;
const hebrew = monthCode => MonthDay.from({calendar: "hebrew", monthCode, day: 1});
for (const [a, b, options] of [
	[new MonthDay(5, 1, "iso8601", 1970), new MonthDay(5, 1, "iso8601", 1972), {month: "short", day: "numeric"}],
	[new MonthDay(1, 1, "iso8601", -1), new MonthDay(1, 2, "iso8601", 1972), {dateStyle: "long"}],
	[hebrew("M05L"), hebrew("M07"), {month: "long", day: "numeric"}],
]) {
	const format = new Intl.DateTimeFormat("en", {calendar: a.calendarId, timeZone: "UTC", ...options});
	const parts = format.formatRangeToParts(a, b);
	for (const part of parts) {
		assert.sameValue(["literal", "month", "day"].includes(part.type), true, part.type);
	}
	for (const [source, date] of [["startRange", a], ["endRange", b]]) {
		checkText(parts.filter(p => p.source === source), format.format(date));
	}
	checkText(parts, format.formatRange(a, b));
}

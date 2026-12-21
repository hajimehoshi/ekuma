// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Calendar range patterns preserve month and weekday forms and sources"
---*/

const start = Date.UTC(2024, 2, 20);
const end = Date.UTC(2024, 4, 21);
function checkSources(parts, field, first, last) {
	const matches = parts.filter(p => p.type === field);
	assert.compareArray(matches.map(p => p.source), ["startRange", "endRange"]);
	assert.compareArray(matches.map(p => p.value), [first, last]);
}

for (const month of ["long", "short"]) {
	const persian = new Intl.DateTimeFormat("fa-IR", {year: "numeric", month, timeZone: "UTC"});
	assert.sameValue(persian.formatRange(start, end), "فروردین تا خرداد ۱۴۰۳");
}
const long = new Intl.DateTimeFormat("fa-IR", {year: "numeric", month: "long", timeZone: "UTC"});
checkSources(long.formatRangeToParts(start, end), "month", "فروردین", "خرداد");
const short = new Intl.DateTimeFormat("fa-IR", {year: "numeric", month: "short", day: "numeric", timeZone: "UTC"});
checkSources(short.formatRangeToParts(start, Date.UTC(2024, 4, 25)), "month", "فروردین", "خرداد");

for (const [locale, expected] of [
	["fa-u-ca-gregory", "ژانویه تا مارس ۲۰۲۴"],
	["fa-u-ca-islamic", "جمادی\u200cالثانی تا رمضان ۱۴۴۵ ه\u200d.ق."],
]) {
	const format = new Intl.DateTimeFormat(locale, {year: "numeric", month: "long", timeZone: "UTC"});
	assert.sameValue(format.formatRange(Date.UTC(2024, 0, 10), Date.UTC(2024, 2, 15)), expected);
}

const buddhist = new Intl.DateTimeFormat("kek-u-ca-buddhist", {
	weekday: "short", month: "short", day: "numeric", timeZone: "UTC",
});
const first = Date.UTC(2024, 0, 1);
const last = Date.UTC(2024, 0, 4);
assert.sameValue(buddhist.formatRange(first, last), "2, 1 Xbʼeen Po - ROʼ,4 Xbʼeen Po");
checkSources(buddhist.formatRangeToParts(first, last), "weekday", "2", "ROʼ");

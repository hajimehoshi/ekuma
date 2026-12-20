// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "DateTimeFormat.prototype.formatRange does not insert unspecified day or month fields for date-only skeletons with timeZoneName, and preserves completion for time skeletons"
---*/

// 1. Year-only + timeZoneName must not insert month or day.
const yearTZ = new Intl.DateTimeFormat("en-US", {
	year: "numeric",
	timeZoneName: "short",
	timeZone: "UTC",
});
const yearTZSame = yearTZ.formatRangeToParts(
	new Date("2024-01-10T00:00:00Z"),
	new Date("2024-06-20T00:00:00Z")
);
assert.sameValue(yearTZSame.some(p => p.type === "month" || p.type === "day"), false, "same-year parts should not have month or day");
assert.sameValue(yearTZSame.every(p => p.source === "shared"), true, "same-year range should collapse to shared");

const yearTZDiff = yearTZ.formatRangeToParts(
	new Date("2024-01-10T00:00:00Z"),
	new Date("2025-06-20T00:00:00Z")
);
assert.sameValue(yearTZDiff.some(p => p.type === "month" || p.type === "day"), false, "diff-year parts should not have month or day");

// 2. Year + month + timeZoneName must not insert day.
const yearMonthTZ = new Intl.DateTimeFormat("en-US", {
	year: "numeric",
	month: "long",
	timeZoneName: "short",
	timeZone: "UTC",
});
const ymSameMonth = yearMonthTZ.formatRangeToParts(
	new Date("2024-03-01T00:00:00Z"),
	new Date("2024-03-25T00:00:00Z")
);
assert.sameValue(ymSameMonth.some(p => p.type === "day"), false, "same-month parts should not have day");
assert.sameValue(ymSameMonth.every(p => p.source === "shared"), true, "same-month range should collapse to shared");

const ymDiffMonth = yearMonthTZ.formatRangeToParts(
	new Date("2024-03-01T00:00:00Z"),
	new Date("2024-05-25T00:00:00Z")
);
assert.sameValue(ymDiffMonth.some(p => p.type === "day"), false, "diff-month parts should not have day");

// 3. Date + actual time fields still complete missing day when dates differ.
const ymTime = new Intl.DateTimeFormat("en-US", {
	year: "numeric",
	month: "short",
	hour: "numeric",
	minute: "2-digit",
	timeZone: "UTC",
});
const ymTimeParts = ymTime.formatRangeToParts(
	new Date("2024-03-01T10:00:00Z"),
	new Date("2024-03-02T12:00:00Z")
);
assert.sameValue(ymTimeParts.some(p => p.type === "day"), true, "mixed date+time skeleton should complete missing day");

// 4. Chinese calendar (yearName 'U' / relatedYear 'r') with year+month+hour does not duplicate year.
const zhChinese = new Intl.DateTimeFormat("zh-CN-u-ca-chinese", {
	year: "numeric",
	month: "long",
	hour: "numeric",
	timeZone: "UTC",
});
const zhParts = zhChinese.formatRangeToParts(
	new Date("2024-03-01T10:00:00Z"),
	new Date("2025-03-01T12:00:00Z")
);
assert.sameValue(zhParts.filter(p => p.type === "yearName").length, 2, "chinese calendar should have two yearName parts");
assert.sameValue(zhParts.some(p => p.type === "year"), false, "chinese calendar should not insert Gregorian year");

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "DateTimeFormat.prototype.formatRange and formatRangeToParts add differing larger date fields for partial date skeletons with timeZoneName and no time fields"
---*/

function checkRangeParts(format, a, b, wantTypes, forbidTypes) {
	const text = format.formatRange(a, b);
	const parts = format.formatRangeToParts(a, b);
	let joined = "";
	for (const p of parts) {
		joined += p.value;
	}
	assert.sameValue(joined, text, "formatRangeToParts values must match formatRange");
	for (const typ of wantTypes) {
		for (const source of ["startRange", "endRange"]) {
			assert.sameValue(
				parts.some(p => p.type === typ && p.source === source),
				true,
				"expected " + typ + " with source " + source + " in " + text
			);
		}
	}
	for (const typ of forbidTypes) {
		assert.sameValue(
			parts.some(p => p.type === typ),
			false,
			"unexpected " + typ + " in " + text
		);
	}
	return text;
}

const tzStyles = ["short", "long", "shortOffset", "longOffset", "shortGeneric", "longGeneric"];

// Exact check for month + day + shortOffset across years (Date and Temporal.Instant).
const mdShortOffset = new Intl.DateTimeFormat("en-US", {
	timeZone: "UTC",
	month: "short",
	day: "numeric",
	timeZoneName: "shortOffset",
});
assert.sameValue(
	mdShortOffset.formatRange(Date.UTC(2020, 0, 1), Date.UTC(2025, 0, 1)),
	"Jan 1, 2020, GMT+0 \u2013 Jan 1, 2025, GMT+0"
);
assert.sameValue(
	mdShortOffset.formatRange(
		Temporal.Instant.from("2020-01-01T00:00:00Z"),
		Temporal.Instant.from("2025-01-01T00:00:00Z")
	),
	"Jan 1, 2020, GMT+0 \u2013 Jan 1, 2025, GMT+0"
);

// All 6 timeZoneName styles with partial date skeletons (no time fields).
const y2020 = new Date("2020-01-01T00:00:00Z");
const y2025Jan1 = new Date("2025-01-01T00:00:00Z");
const y2025Jan5 = new Date("2025-01-05T00:00:00Z");
const y2025Jan8 = new Date("2025-01-08T00:00:00Z");
const y2025Apr1 = new Date("2025-04-01T00:00:00Z");
const bce101 = new Date(Date.UTC(-100, 0, 1));

const inst2020 = Temporal.Instant.from("2020-01-01T00:00:00Z");
const inst2025 = Temporal.Instant.from("2025-01-01T00:00:00Z");

for (const timeZoneName of tzStyles) {
	// 1. month + day: differing years add year; differing eras add year + era.
	const md = new Intl.DateTimeFormat("en-US", {
		timeZone: "UTC",
		month: "short",
		day: "numeric",
		timeZoneName,
	});
	checkRangeParts(md, y2020, y2025Jan1, ["month", "day", "year", "timeZoneName"], ["hour", "minute", "second"]);
	checkRangeParts(md, inst2020, inst2025, ["month", "day", "year", "timeZoneName"], ["hour", "minute", "second"]);
	checkRangeParts(md, bce101, y2025Jan1, ["month", "day", "year", "era", "timeZoneName"], ["hour", "minute", "second"]);

	// 2. day only: differing months add month; differing years add month + year; differing eras add era.
	const dOnly = new Intl.DateTimeFormat("en-US", {
		timeZone: "UTC",
		day: "numeric",
		timeZoneName,
	});
	checkRangeParts(dOnly, y2025Jan1, y2025Apr1, ["month", "day", "timeZoneName"], ["year", "era", "hour"]);
	checkRangeParts(dOnly, y2020, y2025Jan1, ["month", "day", "year", "timeZoneName"], ["era", "hour"]);
	checkRangeParts(dOnly, bce101, y2025Jan1, ["month", "day", "year", "era", "timeZoneName"], ["hour"]);

	// 3. year + month: differing eras add era without inserting day; same month collapses to shared.
	const ym = new Intl.DateTimeFormat("en-US", {
		timeZone: "UTC",
		year: "numeric",
		month: "short",
		timeZoneName,
	});
	checkRangeParts(ym, bce101, y2025Jan1, ["month", "year", "era", "timeZoneName"], ["day", "hour"]);
	const ymSame = ym.formatRangeToParts(y2025Jan1, y2025Jan5);
	assert.sameValue(ymSame.every(p => p.source === "shared"), true, "year+month same-month should collapse: " + timeZoneName);
	assert.sameValue(ymSame.some(p => p.type === "day"), false, "year+month should not insert day: " + timeZoneName);

	// 4. month only: differing years add year without inserting day; same month collapses to shared.
	const mOnly = new Intl.DateTimeFormat("en-US", {
		timeZone: "UTC",
		month: "short",
		timeZoneName,
	});
	checkRangeParts(mOnly, y2020, y2025Jan1, ["month", "year", "timeZoneName"], ["day", "hour"]);
	const mSame = mOnly.formatRangeToParts(y2025Jan1, y2025Jan5);
	assert.sameValue(mSame.every(p => p.source === "shared"), true, "month-only same-month should collapse: " + timeZoneName);

	// 5. weekday only: two Wednesdays 7 days apart add day to distinguish endpoints.
	const wdOnly = new Intl.DateTimeFormat("en-US", {
		timeZone: "UTC",
		weekday: "short",
		timeZoneName,
	});
	checkRangeParts(wdOnly, y2025Jan1, y2025Jan8, ["weekday", "day", "timeZoneName"], ["hour"]);
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Intl.DateTimeFormat.prototype.formatRange detects sexagenary cycle era boundaries in chinese and dangi calendars"
---*/

const d1 = new Date(Date.UTC(1983, 6, 1, 12));
const d2 = new Date(Date.UTC(1984, 6, 1, 12));

for (const calendar of ["chinese", "dangi"]) {
	const dtf = new Intl.DateTimeFormat("en", {
		calendar,
		hour: "numeric",
		timeZone: "UTC",
	});
	// Crossing from cycle 77 (1983) to cycle 78 (1984) selects the era-extended date-time pattern (GyMd).
	assert.sameValue(
		dtf.formatRange(d1, d2),
		"Mo5 21, 1983, 12 PM – Mo6 3, 1984, 12 PM",
		calendar + " cross-cycle range"
	);
	const parts = dtf.formatRangeToParts(d1, d2);
	assert.sameValue(
		parts.map(p => p.value).join(""),
		dtf.formatRange(d1, d2),
		calendar + " formatRangeToParts matches formatRange"
	);
}

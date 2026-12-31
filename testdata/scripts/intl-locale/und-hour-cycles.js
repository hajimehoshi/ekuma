// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Intl.Locale.prototype.getHourCycles resolves und via AddLikelySubtags before looking up preferred hours"
---*/

function assertHourCycles(tag, expected) {
	const actual = new Intl.Locale(tag).getHourCycles();
	assert.compareArray(actual, expected, tag);
	const resolved = new Intl.DateTimeFormat(tag, {hour: "numeric"}).resolvedOptions().hourCycle;
	assert.sameValue(actual[0], resolved, tag + " matches DateTimeFormat");
}

assertHourCycles("und", ["h12"]);
assertHourCycles("und-US", ["h12"]);
assertHourCycles("und-JP", ["h23"]);
assertHourCycles("und-001", ["h12"]);
assertHourCycles("und-Arab", ["h12"]);
assertHourCycles("und-Arab-001", ["h12"]);
assertHourCycles("und-Latn-SY", ["h23"]);

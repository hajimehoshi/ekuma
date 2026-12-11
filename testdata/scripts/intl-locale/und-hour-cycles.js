// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Intl.Locale.prototype.getHourCycles expands und via AddLikelySubtags before looking up preferred hours"
---*/

function assertHourCycles(tag, expected) {
	const actual = new Intl.Locale(tag).getHourCycles();
	assert.sameValue(actual.length, expected.length, tag + " length");
	for (let i = 0; i < expected.length; i++) {
		assert.sameValue(actual[i], expected[i], tag + "[" + i + "]");
	}
	const resolved = new Intl.DateTimeFormat(tag, { hour: "numeric" }).resolvedOptions().hourCycle;
	assert.sameValue(actual[0], resolved, tag + " matches DateTimeFormat");
}

assertHourCycles("und", ["h12"]);
assertHourCycles("und-001", ["h12"]);
assertHourCycles("und-Arab", ["h12"]);
assertHourCycles("und-Arab-001", ["h12"]);
assertHourCycles("und-Latn-SY", ["h23"]);

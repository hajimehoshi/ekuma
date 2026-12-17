// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Temporal unknown era RangeError clips overly long era names on a UTF-8 boundary"
---*/

let caught;
try {
	Temporal.PlainDate.from({
		calendar: "gregory",
		era: "\u3042".repeat(2000),
		eraYear: 1,
		month: 1,
		day: 1,
	});
} catch (e) {
	caught = e;
}
assert.sameValue(caught instanceof RangeError, true);
assert.sameValue(caught.message.length < 1100, true);
assert.sameValue(caught.message.endsWith("..."), true);

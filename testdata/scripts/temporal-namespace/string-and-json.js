// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Temporal namespace keys, string tag and JSON representation"
flags: [noStrict]
---*/

assert.compareArray(Object.getOwnPropertyNames(Temporal), [
	"Instant", "Duration", "PlainDate", "PlainTime", "PlainDateTime",
	"PlainYearMonth", "PlainMonthDay", "ZonedDateTime", "Now",
]);
assert.sameValue(Object.prototype.toString.call(Temporal), "[object Temporal]");
assert.sameValue(JSON.stringify(Temporal), "{}");

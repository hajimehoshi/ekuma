// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "hebrew date fields"
flags: [noStrict]
---*/

const d = Temporal.PlainDate.from("2024-03-15[u-ca=hebrew]");
assert.sameValue(d.era, "am");
assert.sameValue(d.eraYear, 5784);
assert.sameValue(d.year, 5784);
assert.sameValue(d.monthCode, "M06");
assert.sameValue(d.day, 5);
assert.sameValue(d.weekOfYear, undefined);
assert.sameValue(d.monthsInYear, 13);

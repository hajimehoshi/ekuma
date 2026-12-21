// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "deep nesting parses and a deep reviver walk or stringify throws a RangeError"
flags: [noStrict]
---*/

var n = 20000, a = [];
for (var i = 0; i < n; i++) a = [a];
assert.throws(RangeError, () => JSON.stringify(a));
assert.throws(RangeError, () => JSON.parse("[".repeat(n) + "]".repeat(n)));
assert.throws(RangeError, () => JSON.parse("[".repeat(n) + "]".repeat(n), function(k, v) { return v; }));

// The depth check precedes scanning the missing value.
const deep = "[".repeat(10001);
assert.throws(RangeError, () => JSON.parse(deep, (key, value) => value));
assert.throws(RangeError, () => JSON.parse(deep + "0" + "]".repeat(deep.length)));
const withinLimit = "[".repeat(1000) + "0" + "]".repeat(1000);
assert.sameValue(Array.isArray(JSON.parse(withinLimit)), true);

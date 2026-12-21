// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.from gets the iterator method once"
flags: [noStrict]
---*/

var n = 0;
var o = { get [Symbol.iterator]() { n++; return function() { return [1, 2].values(); }; } };
assert.compareArray(Array.from(o), [1, 2]);
assert.sameValue(n, 1);

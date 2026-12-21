// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "destructuring"
flags: [noStrict]
---*/

var {a, b: [c, d = 4, ...rest], ...others} = {a: 1, b: [2, undefined, 5, 6], e: 7, f: 8};
assert.sameValue(a, 1);
assert.sameValue(c, 2);
assert.sameValue(d, 4);
assert.compareArray(rest, [5, 6]);
assert.compareArray(Object.keys(others), ["e", "f"]);

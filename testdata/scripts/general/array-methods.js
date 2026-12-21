// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "array methods"
flags: [noStrict]
---*/

var a = [5, 1, 4]; a.push(3); a.sort(); a.splice(1, 1, "x", "y");
assert.compareArray(a, [1, "x", "y", 4, 5]);
assert.sameValue(a.indexOf("y"), 2);
assert.compareArray(a.slice(-2), [4, 5]);
assert.sameValue(a.reduce((s, v) => s + v, ""), "1xy45");

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "apply forwards the parameters and the extra arguments of the running function"
---*/

function g(x, y, z, w) { return [this.p, arguments.length, x, y, z, w]; }
function none() { return g.apply(this, arguments); }
function one(a) { return g.apply(this, arguments); }
function two(a, b) { return g.apply(this, arguments); }
var o = { p: "o", none: none, one: one, two: two };
assert.compareArray(o.none("a", "b", "c"), ["o", 3, "a", "b", "c", undefined]);
assert.compareArray(o.one(), ["o", 0, undefined, undefined, undefined, undefined]);
assert.compareArray(o.one("d", "e", "f"), ["o", 3, "d", "e", "f", undefined]);
assert.compareArray(o.two("g"), ["o", 1, "g", undefined, undefined, undefined]);
assert.compareArray(o.two("h", "i", "j", "k"), ["o", 4, "h", "i", "j", "k"]);

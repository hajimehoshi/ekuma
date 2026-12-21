// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "object spread copies enumerable data properties into an independent object"
flags: [noStrict]
---*/

var src = {a: 1, b: 2}, c = {...src};
c.a = 3; c.x = 4; src.y = 5;
var f = {...Object.freeze({p: 1, q: 2})}; f.p = 6; f.r = 7;
var n = {...Object.defineProperty({u: 1, v: 2}, "u", {enumerable: false})};
assert.sameValue(src.a, 1);
assert.sameValue("x" in src, false);
assert.sameValue("y" in c, false);
assert.compareArray(Object.keys(c), ["a", "b", "x"]);
assert.sameValue(Object.isFrozen(f), false);
assert.compareArray(Object.keys(f), ["p", "q", "r"]);
assert.sameValue(f.p, 6);
assert.compareArray(Object.keys(n), ["v"]);

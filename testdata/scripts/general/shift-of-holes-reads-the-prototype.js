// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "shift of holes reads the prototype"
flags: [noStrict]
---*/

Array.prototype[2] = "p";
var a = [0, 1, , 3]; for (var i = 4; i < 40; i++) a.push(i);
a.shift();
assert.sameValue(a.length, 39);
assert.sameValue(a.hasOwnProperty(1), true);
assert.sameValue(a[1], "p");
assert.sameValue(38 in a, true);

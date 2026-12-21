// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "unshift and splice move holes"
flags: [noStrict]
---*/

var a = [0, 1, , 3]; a.unshift(9);
var b = [0, 1, , 3, 4]; var r = b.splice(1, 2, 7);
var c = [0, 1, 2, , 4]; c.splice(0, 1); c.splice(1, 0, "x", "y");
assert.sameValue(a.length, 5);
assert.sameValue(a.hasOwnProperty(3), false);
assert.sameValue(a[3], undefined);
assert.sameValue(r.length, 2);
assert.sameValue(r.hasOwnProperty(1), false);
assert.compareArray(b, [0, 7, 3, 4]);
assert.sameValue(c.length, 6);
assert.sameValue(c.hasOwnProperty(4), false);
assert.sameValue(c.hasOwnProperty(2), true);
assert.sameValue(c[2], "y");

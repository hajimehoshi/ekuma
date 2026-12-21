// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "pop with holes"
flags: [noStrict]
---*/

var a = [, 1, 2]; var b = [1, , ];
Array.prototype[1] = "p";
assert.sameValue(a.pop(), 2);
assert.sameValue(a.length, 2);
assert.sameValue(0 in a, false);
assert.sameValue(b.pop(), "p");
assert.sameValue(b.length, 1);
assert.sameValue(b.hasOwnProperty(1), false);
delete Array.prototype[1];

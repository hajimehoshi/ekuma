// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "shift moves holes"
flags: [noStrict]
---*/

var a = [0, 1, , 3]; for (var i = 4; i < 40; i++) a.push(i);
a.shift();
assert.sameValue(a.length, 39);
assert.sameValue(0 in a, true);
assert.sameValue(1 in a, false);
assert.sameValue(2 in a, true);
assert.sameValue(a[2], 3);

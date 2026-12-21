// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "string search at surrogate boundaries"
flags: [noStrict]
---*/

var s = "😀x😀", h = "\ud83d", l = "\ude00";
assert.sameValue(s.indexOf(h), 0);
assert.sameValue(s.indexOf(l, 1), 1);
assert.sameValue(s.indexOf(h, 1), 3);
assert.sameValue(s.indexOf(l + "x" + h), 1);
assert.sameValue(s.lastIndexOf(h), 3);
assert.sameValue(s.lastIndexOf(l, 3), 1);
assert.sameValue(s.lastIndexOf(l + "x" + h), 1);
assert.sameValue(s.includes(h), true);
assert.sameValue(s.indexOf("😀", 1), 3);
assert.sameValue(s.indexOf("x", 1), 2);
assert.sameValue(s.indexOf(h + "x"), -1);

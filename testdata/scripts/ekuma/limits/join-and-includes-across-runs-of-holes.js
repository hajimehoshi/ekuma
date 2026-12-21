// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "join and includes across runs of holes"
flags: [noStrict, noRepeat]
noRepeatReason: "each evaluation builds a string up to the length limit"
---*/

var a = []; a.length = 2 ** 32 - 1; a[3] = "x";
assert.throws(RangeError, () => a.join("ab".repeat(1000)));
var s = "\uDC00\uD800";
assert.sameValue([, , "c", , ].join(s), s + s + "c" + s);
var c = [{ toString() { Array.prototype[2] = "p"; return "o"; } }, , , ]; c.length = 4;
assert.sameValue(c.join("-"), "o--p-");
delete Array.prototype[2];
var d = []; d[100000] = 1;
assert.sameValue(d.includes(undefined), true);
assert.sameValue(d.includes(undefined, 100000), false);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "lone surrogates joined by prepending"
flags: [noStrict]
---*/

var h = "\uD83D", l = "\uDE00";
var s = "", e = h;
for (var i = 0; i < 40; i++) { s = "a" + s; e = "a" + e; }
var t = l + s;
var t2 = l + s;
var x = e + t2;
var w = `${h}${t}`;
var u = h + t;
assert.sameValue(t.length, 41);
assert.sameValue(u.length, 42);
assert.sameValue(u.codePointAt(0), 0x1F600);
assert.sameValue(u === "\u{1F600}" + s, true);
assert.sameValue(w === u, true);
assert.sameValue(x.length, 82);
assert.sameValue(x === "a".repeat(40) + "\u{1F600}" + "a".repeat(40), true);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "lone surrogates joined by concatenation"
flags: [noStrict]
---*/

var h = "\uD83D", l = "\uDE00";
var s = "";
for (var i = 0; i < 40; i++) s += "a";
var t = s + h;
var u = t + l;
var w = `${s}${h}${l}`;
assert.sameValue(t.length, 41);
assert.sameValue(u.length, 42);
assert.sameValue(u.codePointAt(40), 0x1F600);
assert.sameValue(u === s + "\u{1F600}", true);
assert.sameValue(w === u, true);
assert.sameValue(`${h}${l}` === "\u{1F600}", true);

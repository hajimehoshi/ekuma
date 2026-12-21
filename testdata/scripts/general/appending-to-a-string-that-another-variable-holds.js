// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "appending to a string that another variable holds"
flags: [noStrict]
---*/

var r = "";
for (var i = 0; i < 40; i++) r += "ab";
var s = r;
var t = r + "X";
var u = s + "Y";
var v = t + t;
r += "Z";
assert.sameValue(t.slice(78), "abX");
assert.sameValue(u.slice(78), "abY");
assert.sameValue(r.slice(78), "abZ");
assert.sameValue(s.slice(78), "ab");
assert.sameValue(v.length, 162);
assert.sameValue(v.slice(79, 83), "bXab");
assert.sameValue(t === s + "X", true);
assert.sameValue(u === r.slice(0, 80) + "Y", true);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "exec on a string that is not ASCII returns its captures and their code unit indices"
---*/

var u = "the quick brown ᶠᵒˣ jumped over the lazy ᵈᵒᵍ";
var m = /the quick brown ᶠᵒˣ/.exec(u);
assert.sameValue(m[0], "the quick brown ᶠᵒˣ");
assert.sameValue(m.index, 0);

m = /(ᵒ)(z)?(ˣ)/.exec(u);
assert.sameValue(m[0], "ᵒˣ");
assert.sameValue(m[1], "ᵒ");
assert.sameValue(m[2], undefined);
assert.sameValue(m[3], "ˣ");
assert.sameValue(m.index, 17);
assert.sameValue(m[2], undefined);

m = /(ᵍ)()$/.exec(u);
assert.sameValue(m[1], "ᵍ");
assert.sameValue(m[2], "");
assert.sameValue(m[2].length, 0);
assert.sameValue(m.index, 43);

m = /[^]*/.exec(u);
assert.sameValue(m[0], u);

// Code unit indices count a supplementary character as two.
var t = "ab😀cd😀efghij";
m = /(c)(d😀e)/.exec(t);
assert.sameValue(m[1], "c");
assert.sameValue(m[2], "d😀e");
assert.sameValue(m.index, 4);

var g = /ᵒ/g;
assert.sameValue(g.exec(u).index, 17);
assert.sameValue(g.lastIndex, 18);
assert.sameValue(g.exec(u).index, 42);
assert.sameValue(g.lastIndex, 43);
assert.sameValue(g.exec(u), null);
assert.sameValue(g.lastIndex, 0);

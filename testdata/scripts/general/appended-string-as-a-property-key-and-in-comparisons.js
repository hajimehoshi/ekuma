// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "appended string as a property key and in comparisons"
flags: [noStrict]
---*/

var k = "";
for (var i = 0; i < 40; i++) k += "k";
var o = {};
o[k] = 1;
var k2 = k + "!";
o[k2] = 2;
var m = new Map([[k, "m"]]);
var lit = "k".repeat(40);
assert.sameValue(o[lit], 1);
assert.sameValue(o[lit + "!"], 2);
assert.sameValue(m.get(lit), "m");
assert.sameValue(k === lit, true);
assert.sameValue(k < k2, true);
assert.compareArray(Object.keys(o), [lit, lit + "!"]);

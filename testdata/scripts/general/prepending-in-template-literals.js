// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "prepending in template literals"
flags: [noStrict]
---*/

var out = "";
for (var i = 0; i < 50; i++) out = `${i % 10}-${out}`;
var mid = `<${out}>`;
var dbl = `${out}|${out}`;
var same = `${''}${out}`;
assert.sameValue(out.length, 100);
assert.sameValue(out.slice(0, 6), "9-8-7-");
assert.sameValue(mid.slice(0, 4), "<9-8");
assert.sameValue(mid.slice(-3), "0->");
assert.sameValue(dbl.length, 201);
assert.sameValue(same === out, true);
assert.sameValue(out, "9-8-7-6-5-4-3-2-1-0-".repeat(5));

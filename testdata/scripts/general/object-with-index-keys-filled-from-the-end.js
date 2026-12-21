// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "object with index keys filled from the end"
flags: [noStrict]
---*/

var o = { first: 1 }; for (var i = 99; i >= 0; i--) { o[i] = i; if (i === 50) o.mid = 2; }
var k = Object.keys(o);
assert.sameValue(k.length, 102);
assert.sameValue(k[0], "0");
assert.sameValue(k[99], "99");
assert.sameValue(k[100], "first");
assert.sameValue(k[101], "mid");
assert.sameValue(o[75], 75);
assert.sameValue(JSON.stringify(o).slice(-26), "\"99\":99,\"first\":1,\"mid\":2}");

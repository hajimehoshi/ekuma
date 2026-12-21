// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "deleting many properties keeps the order and values of the others"
flags: [noStrict]
---*/

var o = {}, n = 20000;
for (var i = 0; i < n; i++) o["k" + i] = i;
for (var i = 0; i < n; i += 2) delete o["k" + i];
var odd = Object.keys(o);
o.k0 = "again";
delete o.k1;
Object.setPrototypeOf(o, {inherited: 1});
o.last = "x";
for (var i = 3; i < n - 100; i += 2) delete o["k" + i];
Object.freeze(o);
var keys = [];
for (var k in o) keys.push(k);
var a = [];
a[79999] = 0;
for (var i = 0; i < 8000; i++) a[(i * 7919) % 79999] = 8000 - i;
a.sort((x, y) => x - y);
assert.sameValue(odd.length, 10000);
assert.sameValue(odd[0], "k1");
assert.sameValue(odd[n / 2 - 1], "k19999");
assert.sameValue(keys.length, 53);
assert.sameValue(keys[0], "k19901");
assert.compareArray(keys.slice(-3), ["k0", "last", "inherited"]);
assert.sameValue(o.k19999, 19999);
assert.sameValue(JSON.stringify(o).length, 775);
assert.sameValue(Object.isFrozen(o), true);
assert.sameValue(a[0], 0);
assert.sameValue(a[7999], 7999);
assert.sameValue(a[8000], 8000);
assert.sameValue(8000 in a, true);
assert.sameValue(a.length, 80000);

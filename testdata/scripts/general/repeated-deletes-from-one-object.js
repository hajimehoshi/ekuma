// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "repeated deletes from one object"
flags: [noStrict]
---*/

var o = {a: 1, b: 2, c: 3, d: 4, e: 5};
function get(o) { return o.d; }
assert.sameValue(get(o), 4);
delete o.b;
assert.sameValue(get(o), 4);
delete o.a; o.f = 6;
assert.sameValue(get(o), 4);
delete o.e; delete o.d;
assert.sameValue(get(o), undefined);
assert.compareArray(Object.keys(o), ["c", "f"]);
assert.compareArray(Object.values(o), [3, 6]);
var a = []; a[100000] = 0;
for (var i = 0; i < 6; i++) a[i * 1000] = i;
delete a[2000];
assert.compareArray(Object.keys(a), ["0", "1000", "3000", "4000", "5000", "100000"]);
delete a[0]; a[500] = 7;
assert.compareArray(Object.keys(a), ["500", "1000", "3000", "4000", "5000", "100000"]);
assert.sameValue(a[500], 7);
assert.sameValue(a[5000], 5);

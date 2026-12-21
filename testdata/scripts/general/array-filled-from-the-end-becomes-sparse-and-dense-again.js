// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "array filled from the end becomes sparse and dense again"
flags: [noStrict]
---*/

var a = []; for (var i = 99; i >= 0; i--) a[i] = i;
a[1000000] = "far";
var k = Object.keys(a);
assert.sameValue(a.length, 1000001);
assert.sameValue(k.length, 101);
assert.sameValue(k[99], "99");
assert.sameValue(k[100], "1000000");
assert.sameValue(500 in a, false);
assert.sameValue(a[1000000], "far");
a.length = 50;
k = Object.keys(a);
assert.sameValue(a.length, 50);
assert.sameValue(k.length, 50);
assert.sameValue(k[49], "49");
assert.sameValue(1000000 in a, false);
assert.sameValue(a[60], undefined);
a[300] = 3;
assert.sameValue(a.length, 301);
assert.compareArray(Object.keys(a).slice(-2), ["49", "300"]);
for (var i = 299; i >= 50; i--) a[i] = -i;
assert.sameValue(Object.keys(a).length, 301);
assert.sameValue(a.lastIndexOf(3), 300);
assert.sameValue(a[100], -100);
assert.sameValue(a.indexOf(-50), 50);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "array filled from the end keeps the attributes of its elements"
flags: [noStrict]
---*/

var a = [];
Object.defineProperty(a, 150, { value: "ro", writable: false, enumerable: true, configurable: true });
Object.defineProperty(a, 120, { get: function () { return "g"; }, enumerable: false, configurable: true });
for (var i = 199; i >= 0; i--) if (i !== 150 && i !== 120) a[i] = i;
a[150] = "changed";
var k = Object.keys(a);
assert.sameValue(a[150], "ro");
assert.sameValue(Object.getOwnPropertyDescriptor(a, 150).writable, false);
assert.sameValue(a[120], "g");
assert.sameValue(k.length, 199);
assert.sameValue(k.indexOf("120"), -1);
assert.sameValue(a.length, 200);

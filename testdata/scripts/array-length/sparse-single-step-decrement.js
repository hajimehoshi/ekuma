// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Single-step length decrement on sparse arrays handles holes, configurable elements, and non-configurable elements"
---*/

var strict = (function () { return this === undefined; })();

// Sparse array with holes and present configurable elements near the end.
var a = [];
a[100000] = "end";
a[99998] = "keep";
assert.sameValue(a.length, 100001);

// Present configurable element at length - 1 is removed.
a.length--;
assert.sameValue(a.length, 100000);
assert.sameValue(100000 in a, false);

// Hole at length - 1 (99999) shrinks length in one step without affecting 99998.
a.length--;
assert.sameValue(a.length, 99999);
assert.sameValue(99998 in a, true);
assert.sameValue(a[99998], "keep");

// Repeated hole decrements across sparse gaps.
a.length--;
assert.sameValue(a.length, 99998);
assert.sameValue(99998 in a, false);
for (var i = 0; i < 10; i++) {
  a.length--;
}
assert.sameValue(a.length, 99988);

// Non-configurable element at length - 1 stops truncation.
var b = [];
b[200000] = 1;
Object.defineProperty(b, 199999, {value: "fixed", configurable: false, writable: true});
b.length--;
assert.sameValue(b.length, 200000);
assert.sameValue(200000 in b, false);
if (strict) {
  assert.throws(TypeError, function () { b.length--; });
} else {
  b.length--;
}
assert.sameValue(b.length, 200000);
assert.sameValue(b[199999], "fixed");

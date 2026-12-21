// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "auto-accessors"
flags: [noStrict]
---*/

var k = "x";
class A {
	accessor [k] = 1;
	static accessor #s = 2;
	static s() { return A.#s; }
}
class B extends A {}
var d = Object.getOwnPropertyDescriptor(A.prototype, "x"), a = new A(), b = new A();
a.x = 3;
assert.sameValue(a.x, 3);
assert.sameValue(b.x, 1);
assert.sameValue(A.s(), 2);
assert.sameValue(Object.keys(a).length, 0);
assert.sameValue(d.enumerable, false);
assert.sameValue(d.get.name, "get x");
assert.sameValue(d.set.name, "set x");
assert.sameValue(d.get.length, 0);
assert.sameValue(d.set.length, 1);
assert.throws(TypeError, () => d.get.call({}));

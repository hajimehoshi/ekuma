// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "the functions of a decorator access object read, write and find the element in any object"
flags: [noStrict]
---*/

var accesses = [];
function dec(value, ctx) {
	accesses.push(ctx.access);
}
class C {
	@dec accessor a = 1;
	@dec accessor #b = 2;
}
var c = new C(), [a, b] = accesses;
assert.sameValue(a.get(c), 1);
assert.sameValue(b.get(c), 2);
a.set(c, 3);
b.set(c, 4);
assert.sameValue(a.get(c), 3);
assert.sameValue(b.get(c), 4);
assert.sameValue(a.has(c), true);
assert.sameValue(b.has(c), true);
assert.sameValue(a.has({ a: 1 }), true);
assert.sameValue(b.has({ b: 1 }), false);
// The functions do not depend on their receiver.
var { get, set, has } = b;
set(c, 5);
assert.sameValue(get(c), 5);
assert.sameValue(has(c), true);
assert.sameValue(a.get(c), 3);
for (const f of [get, set, has]) assert.throws(TypeError, () => f(1));

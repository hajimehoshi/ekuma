// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "access"
flags: [noStrict]
---*/

var acc = {};
function keep(name) { return (v, c) => { acc[name] = c.access; }; }
class P {
	@keep("x") x = 1;
	@keep("y") #y = 2;
	@keep("m") #m() { return this.#y; }
}
var p = new P();
assert.sameValue(acc.x.get(p), 1);
assert.sameValue(acc.y.get(p), 2);
assert.sameValue(acc.x.has(p), true);
assert.sameValue(acc.y.has(p), true);
assert.sameValue(acc.y.has({}), false);
assert.sameValue(acc.m.get(p).call(p), 2);
acc.x.set(p, 10);
acc.y.set(p, 20);
assert.sameValue(p.x, 10);
assert.sameValue(acc.y.get(p), 20);
assert.sameValue(acc.x.get.length, 1);
assert.sameValue(acc.x.set.length, 2);
assert.sameValue(acc.x.has.name, "has");
assert.throws(TypeError, () => acc.y.get({}));
assert.throws(TypeError, () => acc.x.get(1));

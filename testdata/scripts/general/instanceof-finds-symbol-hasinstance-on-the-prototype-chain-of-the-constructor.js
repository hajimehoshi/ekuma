// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "instanceof finds Symbol.hasInstance on the prototype chain of the constructor"
---*/

var log = [];

class A { static [Symbol.hasInstance](v) { log.push("A"); return v === 1; } }
class B extends A {}
class C extends B {}
assert.sameValue(1 instanceof B, true);
assert.sameValue(new C() instanceof C, false);
assert.sameValue(1 instanceof C.bind(), true);
assert.compareArray(log, ["A", "A", "A"]);

function F() {}
var f = new F();
Object.setPrototypeOf(F, { [Symbol.hasInstance]() { return true; } });
assert.sameValue(({}) instanceof F, true);
assert.sameValue(f instanceof Function.prototype.bind.call(F), true);

Object.setPrototypeOf(F, Object.create(Function.prototype));
assert.sameValue(({}) instanceof F, false);
assert.sameValue(f instanceof F, true);

Object.setPrototypeOf(F, Object.create(Function.prototype, { [Symbol.hasInstance]: { get() { log.push("get"); return function() { return true; }; } } }));
assert.sameValue(({}) instanceof F, true);
assert.sameValue(log.at(-1), "get");

Object.setPrototypeOf(F, {});
assert.sameValue(({}) instanceof F, false);
assert.sameValue(f instanceof F, true);

function G() {}
assert.sameValue(({}) instanceof G, false);
function H() {}
Object.defineProperty(H, Symbol.hasInstance, { value: function() { return true; } });
assert.sameValue(({}) instanceof H, true);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "instanceof sees changes made after a cached check"
---*/

function check(v, F) { return v instanceof F; }
function warm(v, F) { check(v, F); check(v, F); return check(v, F); }

function C() {}
var c = new C();
assert.sameValue(warm(c, C), true);
C.prototype = {};
assert.sameValue(check(c, C), false, "a new prototype object");

function D() {}
var d = new D();
assert.sameValue(warm(d, D), true);
Object.defineProperty(D, Symbol.hasInstance, { value: function () { return false; } });
assert.sameValue(check(d, D), false, "an own @@hasInstance");

function PrivateShape() {}
PrivateShape.spare = 1;
delete PrivateShape.spare;
var x = new PrivateShape();
assert.sameValue(check(x, PrivateShape), true);
Object.defineProperty(PrivateShape, Symbol.hasInstance, { value: function () { return false; } });
assert.sameValue(check(x, PrivateShape), false, "an own @@hasInstance after deleting a property");

class A {}
class B extends A {}
var b = new B();
assert.sameValue(warm(b, B), true);
Object.defineProperty(A, Symbol.hasInstance, { value: function () { return false; } });
assert.sameValue(check(b, B), false, "an inherited @@hasInstance");

function E() {}
var trapped = 0;
var p = new Proxy({}, { getPrototypeOf: function () { trapped++; return E.prototype; } });
assert.sameValue(warm(new E(), E), true);
assert.sameValue(check(p, E), true, "a proxy on the chain");
assert.sameValue(trapped, 1, "the getPrototypeOf trap runs");

function F() {}
assert.sameValue(warm(new F(), F), true);
F.prototype = 1;
var caught;
try { check({}, F); } catch (e) { caught = e; }
assert.sameValue(caught instanceof TypeError, true, "a primitive prototype");

// A single-parameter helper reads its constructor from a global binding.
function Pair(car, cdr) {
	this.car = car;
	this.cdr = cdr;
}
function isPair(value) { return value instanceof Pair; }
function Other() {}

var pair = new Pair(1, 2);
var sub = Object.create(Pair.prototype);
var plain = {};
for (var i = 0; i < 10; i++) {
	assert.compareArray([
		isPair(pair), isPair(sub), isPair(plain), isPair(42),
		isPair("str"), isPair(null), isPair(undefined), isPair(),
	], [true, true, false, false, false, false, false, false]);
}
var queried = false;
var proxied = Object.create(new Proxy({}, {
	getPrototypeOf() {
		queried = true;
		return Pair.prototype;
	},
}));
assert.sameValue(isPair(proxied), true);
assert.sameValue(queried, true);
Pair.prototype = {};
assert.sameValue(isPair(pair), false);
assert.sameValue(isPair(Object.create(Pair.prototype)), true);
Object.defineProperty(Pair, Symbol.hasInstance, {
	value: value => value === 42,
	configurable: true,
});
assert.sameValue(isPair(42), true);
assert.sameValue(isPair(Object.create(Pair.prototype)), false);
delete Pair[Symbol.hasInstance];
Pair = Other.bind(null);
assert.sameValue(isPair(new Other()), true);
Pair = 123;
assert.throws(TypeError, () => isPair(plain));
Pair = function() {};
Object.setPrototypeOf(Pair, {[Symbol.hasInstance]() { return true; }});
assert.sameValue(isPair(999), true);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "an object, array or template literal stored to a variable reads the variable's old value or TDZ, and fields read a variable as it is when they are defined"
---*/

function throwsReference(f) {
	try {
		f();
	} catch (e) {
		return e instanceof ReferenceError;
	}
	return false;
}

assert.sameValue(throwsReference(() => { let o = {a: o}; }), true);
assert.sameValue(throwsReference(() => { const o = {o}; }), true);
assert.sameValue(throwsReference(() => { let a = [a]; }), true);
assert.sameValue(throwsReference(() => { const s = `${s}`; }), true);

(function() {
	var o = {v: 1};
	o = {prev: o, v: 2};
	let a = [1];
	a = [a, ...a];
	let s = "a";
	s = `${s}-${{toString() { s = "z"; return "y"; }}}`;
	assert.sameValue(o.prev.v, 1);
	assert.sameValue(o.v, 2);
	assert.sameValue(a[0][0], 1);
	assert.sameValue(a[1], 1);
	assert.sameValue(s, "a-y");
})();

assert.sameValue((function() {
	const o = {m() { return o; }};
	return o.m() === o;
})(), true);

// A computed key, a spread getter or a property value can reassign a variable between fields.
(function() {
	var x = 1;
	var src = {get g() { x = 3; return 0; }};
	var o = {x, [(x = 2, "b")]: x, c: x, ...src, d: x, e: (x = 4), x2: x};
	assert.sameValue(o.x, 1);
	assert.sameValue(o.b, 2);
	assert.sameValue(o.c, 2);
	assert.sameValue(o.d, 3);
	assert.sameValue(o.e, 4);
	assert.sameValue(o.x2, 4);
})();

(function() {
	let setterCalls = 0;
	Object.defineProperty(Object.prototype, "a", {
		set() { setterCalls++; },
		configurable: true,
	});
	Object.prototype.inherited = 42;
	try {
		function make1(x) { return {a: x}; }
		function make2(l, r) { return {left: l, right: r}; }
		function make3(a, b, c) { return {c, a, b}; }
		function make4(a, b, c, d) { return {a, b, c, d}; }
		const one = make1(10);
		const two = make2(1, 2);
		const three = make3(1, 2, 3);
		const four = make4(1, 2, 3, 4);
		two.extra = 99;
		const next = make2(3, 4);
		const named = {myFn: function() {}};
		let self = {a: 5, b: 6};
		self = {a: self.a + 1, b: self.b + 2};

		assert.sameValue(setterCalls, 0);
		assert.sameValue(one.a, 10);
		assert.sameValue(one.inherited, 42);
		const desc = Object.getOwnPropertyDescriptor(one, "a");
		assert.sameValue(desc.value, 10);
		assert.sameValue(desc.writable, true);
		assert.sameValue(desc.enumerable, true);
		assert.sameValue(desc.configurable, true);
		assert.compareArray(Object.keys(two), ["left", "right", "extra"]);
		assert.compareArray(Object.keys(next), ["left", "right"]);
		assert.sameValue(next.left, 3);
		assert.sameValue(next.right, 4);
		assert.compareArray(Object.keys(three), ["c", "a", "b"]);
		assert.compareArray(Object.keys(four), ["a", "b", "c", "d"]);
		assert.sameValue(named.myFn.name, "myFn");
		assert.sameValue(self.a, 6);
		assert.sameValue(self.b, 8);
	} finally {
		delete Object.prototype.a;
		delete Object.prototype.inherited;
	}
})();

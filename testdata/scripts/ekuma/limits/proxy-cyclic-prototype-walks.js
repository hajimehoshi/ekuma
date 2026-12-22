// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "iterative prototype walks throw RangeError on cyclic and unbounded Proxy prototype chains"
---*/

function Foo() {}

function assertCyclicWalksThrow(p) {
	assert.throws(RangeError, function() {
		for (var k in p) {}
	});
	assert.throws(RangeError, function() {
		Object.prototype.isPrototypeOf.call({}, p);
	});
	assert.throws(RangeError, function() {
		return p instanceof Function;
	});
	assert.throws(RangeError, function() {
		return p instanceof Foo;
	});
	assert.throws(RangeError, function() {
		Object.prototype.__lookupGetter__.call(p, "x");
	});
	assert.throws(RangeError, function() {
		Object.prototype.__lookupSetter__.call(p, "x");
	});
}

// Self-cyclic Proxy (empty target).
{
	var p = new Proxy({}, {});
	p.__proto__ = p;
	assertCyclicWalksThrow(p);
}

// Self-cyclic Proxy with own enumerable properties on target.
{
	var p = new Proxy({ a: 1, b: 2 }, {});
	p.__proto__ = p;
	var seen = [];
	assert.throws(RangeError, function() {
		for (var k in p) {
			seen.push(k);
		}
	});
	assert.compareArray(seen, ["a", "b"]);
	assertCyclicWalksThrow(p);
}

// getPrototypeOf trap forming a cycle (empty).
{
	var obj = {};
	var handler = {};
	var p = new Proxy({}, handler);
	obj.__proto__ = p;
	handler.getPrototypeOf = function() {
		return obj;
	};
	assertCyclicWalksThrow(p);
}

// getPrototypeOf trap forming a cycle with own enumerable properties.
{
	var obj = { b: 2 };
	var handler = {};
	var p = new Proxy({ a: 1 }, handler);
	obj.__proto__ = p;
	handler.getPrototypeOf = function() {
		return obj;
	};
	var seen = [];
	assert.throws(RangeError, function() {
		for (var k in p) {
			seen.push(k);
		}
	});
	assert.compareArray(seen, ["a", "b"]);
	assertCyclicWalksThrow(p);
}

// getPrototypeOf trap returning a fresh Proxy on every call.
{
	var handler = {
		getPrototypeOf: function() {
			return new Proxy({}, handler);
		}
	};
	var p = new Proxy({}, handler);
	assertCyclicWalksThrow(p);
}

// Deep non-cyclic ordinary prototype chain (deeper than MaxEngineDepth) still succeeds.
{
	function DeepBase() {}
	function deepGetter() {
		return 42;
	}
	function deepSetter() {}
	Object.defineProperty(DeepBase.prototype, "x", {
		get: deepGetter,
		set: deepSetter,
		enumerable: true,
		configurable: true
	});
	var cur = new DeepBase();
	for (var i = 0; i < 600; i++) {
		cur = Object.create(cur);
	}
	cur.leaf = 1;

	var keys = [];
	for (var k in cur) {
		keys.push(k);
	}
	assert.compareArray(keys, ["leaf", "x"]);
	assert.sameValue(DeepBase.prototype.isPrototypeOf(cur), true);
	assert.sameValue(Object.prototype.isPrototypeOf.call({}, cur), false);
	assert.sameValue(cur instanceof DeepBase, true);
	assert.sameValue(cur instanceof Foo, false);
	assert.sameValue(Object.prototype.__lookupGetter__.call(cur, "x"), deepGetter);
	assert.sameValue(Object.prototype.__lookupSetter__.call(cur, "x"), deepSetter);
}

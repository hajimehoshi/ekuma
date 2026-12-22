// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "nested closures inside with and sloppy eval capture dynamic scopes only when needed"
flags: [noStrict]
---*/

// Free identifier read, write, typeof, delete, and call receiver from with scope.
(function () {
	var scope = {
		x: 10,
		y: 20,
		z: 30,
		getThis() {
			return this;
		},
	};
	var readX, writeX, typeY, delZ, callMethod, noDynamic;
	with (scope) {
		readX = () => x;
		writeX = (v) => {
			x = v;
		};
		typeY = () => typeof y;
		delZ = () => delete z;
		callMethod = () => getThis();
		noDynamic = (a, b) => a + b;
	}
	assert.sameValue(readX(), 10);
	writeX(99);
	assert.sameValue(scope.x, 99);
	assert.sameValue(readX(), 99);
	assert.sameValue(typeY(), "number");
	assert.sameValue(delZ(), true);
	assert.sameValue("z" in scope, false);
	assert.sameValue(callMethod(), scope);
	assert.sameValue(noDynamic(3, 4), 7);
})();

// Intermediate function that only needs an inner with scope vs an outer with scope.
(function () {
	var outer = { x: "outer-x", y: "outer-y" };
	var inner = { x: "inner-x" };
	var makeInnerOnly, makeNeedsOuter;
	with (outer) {
		makeInnerOnly = function () {
			var x = "local-x";
			with (inner) {
				return () => x;
			}
		};
		makeNeedsOuter = function () {
			with (inner) {
				return () => y;
			}
		};
	}
	var fInner = makeInnerOnly();
	assert.sameValue(fInner(), "inner-x");
	delete inner.x;
	assert.sameValue(fInner(), "local-x");

	var fOuter = makeNeedsOuter();
	assert.sameValue(fOuter(), "outer-y");
})();

// Transitive nested closure with direct eval inside with.
(function () {
	var scope = { secret: 77 };
	var outerFn;
	with (scope) {
		outerFn = function () {
			return function () {
				return eval("secret");
			};
		};
	}
	assert.sameValue(outerFn()(), 77);
})();

// Arrow function referencing arguments across a with scope.
(function () {
	function test(a) {
		var scope = { arguments: "from-with" };
		var arrow, plain;
		with (scope) {
			arrow = () => arguments;
			plain = function () {
				return arguments[0];
			};
		}
		assert.sameValue(arrow(), "from-with");
		assert.sameValue(plain(123), 123);
		delete scope.arguments;
		assert.sameValue(arrow()[0], a);
	}
	test("arg0");
})();

// Class with default constructor and dynamic-scope field initializer inside with.
(function () {
	var scope = { fieldVal: 42 };
	var C, D;
	class Base {
		constructor(v) {
			this.baseVal = v;
		}
	}
	with (scope) {
		C = class {
			v = fieldVal;
		};
		D = class extends Base {
			v = fieldVal + 1;
		};
	}
	assert.sameValue(new C().v, 42);
	var d = new D(5);
	assert.sameValue(d.baseVal, 5);
	assert.sameValue(d.v, 43);
})();

// Sloppy direct eval dynamic binding accessed by a nested closure.
(function () {
	function make() {
		eval("var dyn = 55;");
		return [() => dyn, () => 1 + 2];
	}
	var pair = make();
	assert.sameValue(pair[0](), 55);
	assert.sameValue(pair[1](), 3);
})();

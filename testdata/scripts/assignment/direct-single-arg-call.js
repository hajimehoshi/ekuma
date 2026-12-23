// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "direct single-argument call super-instruction (OpCall1) across leaf, non-leaf, and edge cases"
---*/

// 1. LeafReturnConst, LeafReturnParam, LeafStepUpval (used, unused, fused with OpAdd).
(function() {
	function retConst(a) { return 3; }
	function retParam(a) { return a; }
	var total = 0;
	function stepUpval(a) { total++; }

	var sum = 0;
	for (var j = 0; j < 10; j++) {
		sum += retConst(j);
		sum += retParam(j);
		stepUpval(j);
	}
	assert.sameValue(sum, 30 + 45);
	assert.sameValue(total, 10);
})();

// 2. Non-leaf calls: 0 params with arguments/extraBase, 1 param, 2 params with default, recursion.
(function() {
	function zeroParamArgs() { return arguments.length * 10 + arguments[0]; }
	function twoParamDefault(x, y = 5) { return x + y; }
	function fact(n) { return n <= 1 ? 1 : n * fact(n - 1); }

	var acc = 0;
	for (var i = 1; i <= 5; i++) {
		acc += zeroParamArgs(i);
		acc += twoParamDefault(i);
	}
	assert.sameValue(acc, (11 + 12 + 13 + 14 + 15) + (6 + 7 + 8 + 9 + 10));
	assert.sameValue(fact(6), 720);
})();

// 3. SimpleNewWrapper, native, bound, Proxy apply, generator, class constructor, non-callable.
(function() {
	function Box(v) { this.v = v; }
	function makeBox(x) { return new Box(x); }
	assert.sameValue(makeBox(7).v, 7);

	var abs = Math.abs;
	assert.sameValue(abs(-9), 9);

	var bound = (function(a, b) { return a + b; }).bind(null, 10);
	assert.sameValue(bound(5), 15);

	var proxied = new Proxy(function(x) { return x * 2; }, {
		apply(target, thisArg, args) { return target(args[0]) + 1; }
	});
	assert.sameValue(proxied(4), 9);

	function* gen(x) { yield x + 1; }
	assert.sameValue(gen(6).next().value, 7);

	class C { constructor(x) { this.x = x; } }
	assert.throws(TypeError, function() { C(1); });

	var notFn = 123;
	assert.throws(TypeError, function() { notFn(1); });

	// Callee mutated during argument evaluation must still call original callee.
	var f = function(x) { return x + 100; };
	var g = function(x) { return x + 200; };
	var r = f((f = g, 5));
	assert.sameValue(r, 105);
})();

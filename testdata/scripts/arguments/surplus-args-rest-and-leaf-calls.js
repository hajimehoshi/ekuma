// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Surplus arguments with arguments/rest parameters and transitions between leaf and non-leaf callees"
---*/

function leafAdd(a, b) {
	return a + b;
}

function restSum(a, ...rest) {
	let s = a;
	for (let i = 0; i < rest.length; i++) {
		s += rest[i];
	}
	return s;
}

function argsSum(a) {
	let s = a;
	for (let i = 1; i < arguments.length; i++) {
		s += arguments[i];
	}
	return s;
}

function deepRest(n, ...rest) {
	if (n <= 0) {
		return rest[0] + rest[1];
	}
	return deepRest(n - 1, rest[0] + 1, rest[1] + 2, n);
}

// Alternate leaf and non-leaf callees with surplus arguments at one call site.
function dispatch(fn, a, b, c, d) {
	return fn(a, b, c, d);
}

for (let i = 0; i < 10; i++) {
	assert.sameValue(dispatch(leafAdd, i, 2, 100, 200), i + 2, "leaf with surplus args");
	assert.sameValue(dispatch(restSum, i, 2, 3, 4), i + 9, "restSum with surplus args");
	assert.sameValue(dispatch(argsSum, i, 2, 3, 4), i + 9, "argsSum with surplus args");
}

// Transition a method call site between a leaf getter and a non-leaf callee with surplus args.
const leafObj = {
	x: 10,
	get() {
		return this.x;
	},
};
const nonLeafObj = {
	x: 10,
	get(a, ...rest) {
		return this.x + a + rest.length;
	},
};

function callMethod(obj) {
	return obj.get(1, 2, 3);
}

for (let i = 0; i < 6; i++) {
	assert.sameValue(callMethod(leafObj), 10, "leaf method with surplus args");
	assert.sameValue(callMethod(nonLeafObj), 13, "non-leaf method with surplus args");
}

// Surplus arguments across frame block boundary (depth 70 > 64).
assert.sameValue(deepRest(70, 1, 2, 0), 213, "deep recursion with rest surplus args");

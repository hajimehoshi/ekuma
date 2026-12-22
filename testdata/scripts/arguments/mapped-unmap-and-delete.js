// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "mapped arguments preserve parameter links, unmapping, and remaining elements across deletions and redefinitions"
flags: [noStrict]
---*/

function testDeleteAll(a, b, c) {
	a = 10;
	assert.sameValue(arguments[0], 10);
	assert.sameValue(delete arguments[0], true);
	assert.sameValue(delete arguments[1], true);
	assert.sameValue(delete arguments[2], true);
	assert.sameValue(0 in arguments, false);
	assert.sameValue(1 in arguments, false);
	assert.sameValue(2 in arguments, false);
	assert.sameValue(arguments.length, 3);
	assert.sameValue(arguments.callee, testDeleteAll);

	arguments[0] = 99;
	assert.sameValue(a, 10);
	a = 20;
	assert.sameValue(arguments[0], 99);
}
testDeleteAll(1, 2, 3);

function testDefineUnmap(a, b, c) {
	Object.defineProperty(arguments, 0, { value: 11, writable: false });
	assert.sameValue(a, 11);
	a = 12;
	assert.sameValue(arguments[0], 11);

	let getterVal = 21;
	Object.defineProperty(arguments, 1, {
		get() { return getterVal; },
		configurable: true,
	});
	b = 22;
	assert.sameValue(arguments[1], 21);

	const args = arguments;
	Object.defineProperty(args, 2, { configurable: false });
	assert.throws(TypeError, function () {
		Object.defineProperty(args, 2, { get() { return 0; } });
	});
	// Failed redefinition must leave parameter 2 mapped.
	c = 33;
	assert.sameValue(arguments[2], 33);
	arguments[2] = 34;
	assert.sameValue(c, 34);

	Object.defineProperty(arguments, 2, { writable: false });
	c = 35;
	assert.sameValue(arguments[2], 34);
}
testDefineUnmap(1, 2, 3);

function testTailDelete(a, b, c, d) {
	assert.sameValue(delete arguments[3], true);
	assert.sameValue(delete arguments[2], true);
	assert.sameValue(delete arguments[1], true);
	a = 42;
	assert.sameValue(arguments[0], 42);
	arguments[0] = 43;
	assert.sameValue(a, 43);
	assert.sameValue(arguments.length, 6);
	assert.sameValue(arguments[4], 5);
	assert.sameValue(arguments[5], 6);
	assert.compareArray(Object.keys(arguments), ["0", "4", "5"]);
}
testTailDelete(1, 2, 3, 4, 5, 6);

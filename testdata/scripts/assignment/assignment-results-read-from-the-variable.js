// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "the result of an assignment to a variable, used as an operand or assigned on, is the assigned value"
---*/

(function() {
	let x = 0;
	const sum = (x = 1) + (x = 2);
	assert.sameValue(sum, 3);
	assert.sameValue(x, 2);
})();

(function() {
	let x, o = {p: 1};
	const same = (x = o.p) === (x = 2, 1);
	assert.sameValue(same, true);
	assert.sameValue(x, 2);
})();

(function() {
	let a = 1, b = 2;
	a = (b = a + 10);
	assert.sameValue(a, 11);
	assert.sameValue(b, 11);
})();

(function() {
	let a = 1, b = 0;
	a = (b ||= a + 1);
	assert.sameValue(a, 2);
	assert.sameValue(b, 2);
})();

assert.compareArray((function() {
	"use strict";
	let a = 1;
	try {
		a = (notDeclaredAnywhere = 5);
	} catch (e) {
		return [a, e.constructor.name];
	}
})(), [1, "ReferenceError"]);

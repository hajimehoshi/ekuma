// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a[++i] and a[i++] leave the counter updated when the read throws, also after reads that did not"
---*/

function prefix(a, n, expected, index) {
	var i = -1, v = [];
	try {
		for (var k = 0; k < n; k++) v.push(a[++i]);
	} catch (e) {
		v.push(e.constructor.name);
	}
	assert.compareArray(v, expected);
	assert.sameValue(i, index);
}
function postfix(a, n, expected, index) {
	var i = 0, v = [];
	try {
		for (var k = 0; k < n; k++) v.push(a[i++]);
	} catch (e) {
		v.push(e.constructor.name);
	}
	assert.compareArray(v, expected);
	assert.sameValue(i, index);
}

var getter = [1, 2, 3, 4];
Object.defineProperty(getter, 2, { get() { throw new EvalError("g"); } });
for (var n = 0; n < 3; n++) {
	prefix(getter, 4, [1, 2, "EvalError"], 2);
	prefix(null, 1, ["TypeError"], 0);
	postfix(getter, 4, [1, 2, "EvalError"], 3);
	postfix(null, 1, ["TypeError"], 1);
}

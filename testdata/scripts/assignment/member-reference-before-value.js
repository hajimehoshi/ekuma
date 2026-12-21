// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a member assignment stores through the object and key evaluated before the value"
---*/

(function() {
	let a = [], old = a, j = 0;
	a[j] = (j = 1, 5);
	assert.sameValue(old[0], 5);
	assert.sameValue(old[1], undefined);
})();

(function() {
	var a = {}, old = a;
	a.x = (a = {}, 5);
	assert.sameValue(old.x, 5);
	assert.sameValue(a.x, undefined);
})();

(function() {
	var a = [], old = a, j = 0;
	a[j] = (j = 1, a = [], 5);
	assert.sameValue(old[0], 5);
	assert.sameValue(old[1], undefined);
	assert.sameValue(a.length, 0);
})();

(function() {
	let a = {}, old = a, k = "p";
	a[k] += (a = {}, k = "q", "v");
	assert.sameValue(old.p, "undefinedv");
	assert.sameValue(old.q, undefined);
	assert.sameValue(a.p, undefined);
})();

(function() {
	let a = {}, old = a, k = "p";
	a[k] ??= (a = {}, k = "q", "v");
	assert.sameValue(old.p, "v");
	assert.sameValue(old.q, undefined);
	assert.sameValue(a.p, undefined);
})();

{
	let a = {}, old = a, j = 0;
	a[j] = (j = 1, a = {}, 5);
	assert.sameValue(old[0], 5);
	assert.sameValue(old[1], undefined);
	assert.sameValue(a[0], undefined);
}

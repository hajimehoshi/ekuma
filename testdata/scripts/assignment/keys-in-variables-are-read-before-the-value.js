// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a key in a variable, or updated in place, is read before the value changes the variable, and converted once"
---*/

(function() {
	let a = [1, 2, 3], i = 0;
	a[++i] += (i = 5, 10);
	assert.compareArray(a, [1, 12, 3]);
	assert.sameValue(i, 5);
})();

(function() {
	let a = [], i = 0;
	a[++i] = (i = 5);
	assert.sameValue(a[1], 5);
	assert.sameValue(a[5], undefined);
	assert.sameValue(i, 5);
})();

(function() {
	let n = 0, k = {toString() { n++; return "p"; }}, o = {p: 1};
	o[k] += 1;
	o[k]++;
	o[k] ||= 9;
	assert.sameValue(o.p, 3);
	assert.sameValue(n, 3);
})();

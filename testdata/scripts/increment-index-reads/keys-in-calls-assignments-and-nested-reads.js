// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a[++i] and a[i++] as callees, as values of their own counter, in compound assignments and nested in other reads use each key once and the counter in order"
---*/

var methods = [
	function () { return "m0 " + this.length; },
	function () { return "m1 " + (this === methods); },
	function () { return "m2"; },
	function () { return "m3"; },
];
function calls(i) { return [methods[i++](), methods[++i](), i]; }
// The read's value replaces the counter that the increment wrote.
function ownCounterPostfix(a, i) { i = a[i++]; return i; }
function ownCounterPrefix(a, i) { i = a[++i]; return i; }
function assignment(a, i) {
	var r = a[i++] += a[i++];
	assert.compareArray(a, [3, 2, 3]);
	assert.sameValue(r, 3);
	assert.sameValue(i, 2);
}
function nested(a, i) { return [a[++i][++i], a[i++][i++], i]; }
for (var n = 0; n < 3; n++) {
	assert.compareArray(calls(0), ["m0 4", "m2", 2]);
	assert.compareArray(calls(1), ["m1 true", "m3", 3]);
	assert.sameValue(ownCounterPostfix([10, 20], 0), 10);
	assert.sameValue(ownCounterPrefix([10, 20], 0), 20);
	assignment([1, 2, 3], 0);
	assert.compareArray(nested([[1, 2], [3, 4, 5], [6, 7, 8, 9], [10]], -1), [2, 5, 3]);
}

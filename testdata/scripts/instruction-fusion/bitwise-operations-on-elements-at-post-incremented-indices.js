// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a[i] & m, a[i++] >> n and w[j++] = v with arrays filled from the end, holes, strings, large numbers and indices that are not integers"
---*/

function amStep(a, w, i, j, n) {
	let acc = 0;
	while (--n >= 0) {
		const l = a[i] & 0x3fff;
		const h = a[i++] >> 14;
		acc += l + h;
		w[j++] = (l + h) & 0xfffffff;
	}
	return [acc, i, j];
}

// Arrays filled from the end.
const a = new Array();
const w = new Array();
for (let k = 25; k >= 0; --k) {
	a[k] = (k << 14) | (k + 7);
	w[k] = 0;
}
const sums = amStep(a, w, 0, 0, 26);

// A negative number, a large number, a string and a hole.
function bitOps(arr, idx) {
	return [arr[idx] & 0xff, arr[idx] >> 4];
}
const mixed = [0x1234, -32, 1e25, "0x55", , 0x7fffffff];
const bits = [
	bitOps(mixed, 0),
	bitOps(mixed, 1),
	bitOps(mixed, 2),
	bitOps(mixed, 3),
	bitOps(mixed, 4),
	bitOps(mixed, 5),
];

// Stores past the end, at an index that is not an integer, and at -0.
function postIncSet(w, j, l) {
	w[j++] = l & 0xffff;
	return j;
}
const grow = [];
const j1 = postIncSet(grow, 0, 0x12345);
const j2 = postIncSet(grow, 1.5, 0x23456);
const j3 = postIncSet(grow, 1, 1e25);
const j4 = postIncSet(grow, -0, 0xabcd);

// Reads of a hole, past the end, at -0 and from an object.
function postIncGet(a, i) {
	const v = a[i++] >> 1;
	return [v, i];
}
const gArr = [10, , 30];
const reads = [
	postIncGet(gArr, 0),
	postIncGet(gArr, 1),
	postIncGet(gArr, 5),
	postIncGet(gArr, -0),
	postIncGet({ 0: 42 }, 0),
];

// The old value of the index is used again.
function liveKey(a, w, i, j, l) {
	let x, y;
	const v = a[x = i++] >> 1;
	w[y = j++] = l & 0xff;
	return [v, x, i, y, j, w[y]];
}
const live = liveKey([20, 40], [0, 0], 0, 1, 0x1ab);

assert.compareArray(sums, [832, 26, 26]);
assert.sameValue(w.reduce((p, c) => p + c, 0), 832);
assert.compareArray(bits.flat(), [52, 291, 224, -2, 0, -134217728, 85, 5, 0, 0, 255, 134217727]);
assert.compareArray([j1, j2, j3, j4, grow[0], grow[1], grow["1.5"]], [1, 2.5, 2, 1, 43981, 0, 13398]);
assert.compareArray(reads.flat(), [5, 1, 0, 2, 0, 6, 5, 1, 21, 1]);
assert.compareArray(live, [10, 0, 1, 1, 2, 171]);

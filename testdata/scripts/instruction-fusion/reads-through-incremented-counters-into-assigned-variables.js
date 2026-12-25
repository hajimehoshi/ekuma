// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "sums of a[++i] keep the values and the counters when the array, the sum or a counter is assigned from one of the reads"
---*/

const results = (function() {
	function distinct(a, i, b, s) {
		let j = i + 1;
		return [s + a[++i] + a[++b] + a[++j], a.length, i, b, j, s];
	}
	function assignArrayFirst(a, i, b, s) {
		let j = i + 1;
		a = a[++i];
		return [s + a + a[++b] + a[++j], a, i, b, j, s];
	}
	function assignArrayBetween(a, i, b, s) {
		a = a[++i];
		return [s + a + a[++a] + a[++b], a, i, b, s];
	}
	function sharedCounter(a, i, b, s) {
		return [s + a[++i] + a[++i] + a[++i], i, s];
	}
	function sumInCounter(a, i, b, s) {
		i = i + a[++i] + a[++b] + a[++s];
		return [i, b, s];
	}
	function sumInArray(a, i, b, s) {
		a = s + a[++i] + a[++b] + a[++s];
		return [a, i, b, s];
	}
	function sumInLastCounter(a, i, b, s) {
		let r = s + a[++i];
		let t1 = a[++b];
		r = r + t1;
		b = r + a[++s];
		return [r, i, b, s];
	}

	const numbers = [];
	for (let k = 0; k < 32; k++) numbers.push(k + 0.5);
	const numbersWithOne = [];
	for (let k = 0; k < 32; k++) numbersWithOne.push(k === 1 ? 1 : k + 0.5);

	const out = [];
	for (let iter = 0; iter < 5; iter++) {
		out.push(distinct(numbers, iter, iter + 1, 10));
		out.push(assignArrayFirst(numbers, 0, 1, 10));
		out.push(assignArrayBetween(numbersWithOne, 0, 2, 10));
		out.push(sharedCounter(numbers, iter, 0, 1.25));
		out.push(sumInCounter(numbers, 0, 1, 2));
		out.push(sumInArray(numbers, 0, 1, 2));
		out.push(sumInLastCounter(numbers, 0, 1, 2));
	}
	// Indices past the end and between elements, and an array that is null.
	out.push(distinct(numbers, 29, 30, 0));
	out.push(distinct(numbers, 0.5, 1, -0));
	try {
		distinct(null, 0, 1, 2);
	} catch (e) {
		out.push(e.name);
	}
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	16.5, 32, 1, 2, 2, 10,
	NaN, 1.5, 1, 2, 2, 10,
	NaN, 2, 1, 3, 10,
	8.75, 3, 1.25,
	7.5, 2, 3,
	9.5, 1, 2, 3,
	6, 1, 9.5, 3,
	19.5, 32, 2, 3, 3, 10,
	NaN, 1.5, 1, 2, 2, 10,
	NaN, 2, 1, 3, 10,
	11.75, 4, 1.25,
	7.5, 2, 3,
	9.5, 1, 2, 3,
	6, 1, 9.5, 3,
	22.5, 32, 3, 4, 4, 10,
	NaN, 1.5, 1, 2, 2, 10,
	NaN, 2, 1, 3, 10,
	14.75, 5, 1.25,
	7.5, 2, 3,
	9.5, 1, 2, 3,
	6, 1, 9.5, 3,
	25.5, 32, 4, 5, 5, 10,
	NaN, 1.5, 1, 2, 2, 10,
	NaN, 2, 1, 3, 10,
	17.75, 6, 1.25,
	7.5, 2, 3,
	9.5, 1, 2, 3,
	6, 1, 9.5, 3,
	28.5, 32, 5, 6, 6, 10,
	NaN, 1.5, 1, 2, 2, 10,
	NaN, 2, 1, 3, 10,
	20.75, 7, 1.25,
	7.5, 2, 3,
	9.5, 1, 2, 3,
	6, 1, 9.5, 3,
	93.5, 32, 30, 31, 31, 0,
	NaN, 32, 1.5, 2, 2.5, -0,
	"TypeError",
]);

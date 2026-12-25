// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a[++i] and a[i++] followed by an addition or a bitwise operation read arrays, typed arrays, array-like objects and strings"
---*/

const results = (function() {
	function pre3(a, i, b, s) {
		let j = b + 1;
		return [s + a[++i] + a[++b] + a[++j], i, b, j];
	}
	function postMask(a, i, s) {
		const x = a[i++] & 15;
		const y = a[i++] >> 1;
		s = s + x + y;
		return [s, i, x, y];
	}
	function postIntoArray(a, i) {
		a = a[i++] & 7;
		return [a, i];
	}
	const numbers = [1.5, 2.5, 3.5, 4.5, 5.5, 6.5, 7.5];
	const integers = [10, 20, 30, 40, 50, 60, 70];
	const mixed = [1, "2", { valueOf() { return 3; } }, , 5, 6, 7];
	const f64 = new Float64Array([1.25, 2.5, 3.75, 5.0, 6.25, 7.5]);
	const i32 = new Int32Array([11, 22, 33, 44, 55, 66]);
	const u8 = new Uint8Array([3, 7, 15, 31, 63, 127]);
	const plain = { 0: 1, 1: 2, 2: 3, 3: 4, 4: 5, 5: 6 };

	const out = [];
	for (const arr of [numbers, integers, mixed, f64, i32, u8, plain, "abcdefg"]) {
		for (let iter = 0; iter < 3; iter++) {
			out.push(pre3(arr, 0, 1, iter));
			out.push(postMask(arr, 0, iter));
			out.push(postIntoArray(arr, iter));
		}
	}
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	10.5, 1, 2, 3,
	2, 2, 1, 1,
	1, 1,
	11.5, 1, 2, 3,
	3, 2, 1, 1,
	2, 2,
	12.5, 1, 2, 3,
	4, 2, 1, 1,
	3, 3,
	90, 1, 2, 3,
	20, 2, 10, 10,
	2, 1,
	91, 1, 2, 3,
	21, 2, 10, 10,
	4, 2,
	92, 1, 2, 3,
	22, 2, 10, 10,
	6, 3,
	"023undefined", 1, 2, 3,
	2, 2, 1, 1,
	1, 1,
	"123undefined", 1, 2, 3,
	3, 2, 1, 1,
	2, 2,
	"223undefined", 1, 2, 3,
	4, 2, 1, 1,
	3, 3,
	11.25, 1, 2, 3,
	2, 2, 1, 1,
	1, 1,
	12.25, 1, 2, 3,
	3, 2, 1, 1,
	2, 2,
	13.25, 1, 2, 3,
	4, 2, 1, 1,
	3, 3,
	99, 1, 2, 3,
	22, 2, 11, 11,
	3, 1,
	100, 1, 2, 3,
	23, 2, 11, 11,
	6, 2,
	101, 1, 2, 3,
	24, 2, 11, 11,
	1, 3,
	53, 1, 2, 3,
	6, 2, 3, 3,
	3, 1,
	54, 1, 2, 3,
	7, 2, 3, 3,
	7, 2,
	55, 1, 2, 3,
	8, 2, 3, 3,
	7, 3,
	9, 1, 2, 3,
	2, 2, 1, 1,
	1, 1,
	10, 1, 2, 3,
	3, 2, 1, 1,
	2, 2,
	11, 1, 2, 3,
	4, 2, 1, 1,
	3, 3,
	"0bcd", 1, 2, 3,
	0, 2, 0, 0,
	0, 1,
	"1bcd", 1, 2, 3,
	1, 2, 0, 0,
	0, 2,
	"2bcd", 1, 2, 3,
	2, 2, 0, 0,
	0, 3,
]);

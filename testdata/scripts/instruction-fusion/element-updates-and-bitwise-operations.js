// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a[i] += b, ++a[i] and stores of masked values update arrays and typed arrays, also when the result is assigned to the array or the index"
---*/

const results = (function() {
	function updVar(a, i, b) {
		a[i] += b;
		a[i] += 1;
		++a[i];
		--a[i];
		return [a[i], i, b];
	}
	function updConst(a, b) {
		a[0] += b;
		a[1] += 2;
		++a[2];
		return [a[0], a[1], a[2]];
	}
	function updIntoOperands(a, i, b) {
		i = (a[i] += i);
		a = (a[0] += b);
		return [a, i];
	}
	function bitPostIncStore(a, i, b) {
		a[i++] = b & 255;
		a[i++] = i & 255;
		const shifted = (a[0] & 255) << 2;
		const added = (a[1] & 255) + b;
		return [i, shifted, added];
	}
	const numbers = [1.5, 2.5, 3.5, 4.5];
	const integers = [1, 2, 3, 2147483647];
	const mixed = [10, "x", , 40];
	const ta = new Int32Array([5, 6, 7, 8]);
	const fta = new Float64Array([0.5, 1.5, 2.5, 3.5]);

	const out = [];
	for (let iter = 0; iter < 4; iter++) {
		out.push(updVar(numbers, iter % 4, 2.25));
		out.push(updVar(integers, iter % 4, 1));
		out.push(updVar(mixed, iter % 4, 1));
		out.push(updVar(ta, iter % 4, 3));
		out.push(updVar(fta, iter % 4, -0));
		out.push(updConst(numbers, iter));
		out.push(updConst(integers, iter));
		out.push(updConst(ta, iter));
		out.push(bitPostIncStore(numbers, 0, iter * 13 + 7));
		out.push(bitPostIncStore(integers, 0, iter * 17 + 9));
		out.push(bitPostIncStore(ta, 0, iter * 19 + 11));
	}
	out.push(updIntoOperands([1, 2, 3], 1, 5));
	out.push(updIntoOperands([1.5, 2.5, 3.5], 0, 2.5));
	out.push(numbers, integers, mixed, [...ta], [...fta]);
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	4.75, 0, 2.25,
	3, 0, 1,
	12, 0, 1,
	9, 0, 3,
	1.5, 0, -0,
	4.75, 4.5, 4.5,
	3, 4, 4,
	9, 8, 8,
	2, 28, 9,
	2, 36, 11,
	2, 44, 13,
	5.25, 1, 2.25,
	4, 1, 1,
	NaN, 1, 1,
	6, 1, 3,
	2.5, 1, -0,
	8, 7.25, 5.5,
	10, 6, 5,
	12, 8, 9,
	2, 80, 22,
	2, 104, 28,
	2, 120, 32,
	8.75, 2, 2.25,
	7, 2, 1,
	NaN, 2, 1,
	13, 2, 3,
	3.5, 2, -0,
	22, 4, 9.75,
	28, 4, 8,
	32, 4, 14,
	2, 132, 35,
	2, 172, 45,
	2, 196, 51,
	7.75, 3, 2.25,
	2147483649, 3, 1,
	42, 3, 1,
	12, 3, 3,
	4.5, 3, -0,
	36, 4, 10.75,
	46, 4, 9,
	52, 4, 15,
	2, 184, 48,
	2, 240, 62,
	2, 272, 70,
	6, 3,
	4, 1.5,
	46, 2, 10.75, 7.75,
	60, 2, 9, 2147483649,
	12, NaN, NaN, 42,
	68, 2, 15, 12,
	1.5, 2.5, 3.5, 4.5,
]);

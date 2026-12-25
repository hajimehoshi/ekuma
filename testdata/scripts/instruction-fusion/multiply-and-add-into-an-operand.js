// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a = a * b + a and s = a * b + s read their operands before they assign them, for numbers, BigInts and strings"
---*/

const results = (function() {
	function ma1(a, b, s) {
		a = a * b + a;
		b = a * b + b;
		s = a * b + s;
		return [a, b, s];
	}
	const out = [];
	for (let iter = 0; iter < 4; iter++) {
		out.push(ma1(iter + 1.5, 2.5, 0.25));
		out.push(ma1(BigInt(iter + 3), 5n, 7n));
		out.push(ma1(2, 3, "x"));
	}
	out.push(ma1(0, -0, -0));
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	5.25, 15.625, 82.28125,
	18n, 95n, 1717n,
	8, 27, "216x",
	8.75, 24.375, 213.53125,
	24n, 125n, 3007n,
	8, 27, "216x",
	12.25, 33.125, 406.03125,
	30n, 155n, 4657n,
	8, 27, "216x",
	15.75, 41.875, 659.78125,
	36n, 185n, 6667n,
	8, 27, "216x",
	0, -0, -0,
]);

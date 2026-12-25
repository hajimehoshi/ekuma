// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "products and sums of numbers, strings and objects are the same when they are stored to an element first"
---*/

const results = (function() {
	function store(a, i, b, s) {
		a[i] = (b * s + i) * b;
		const x = a[i];
		a[i] = s - b * i;
		const y = a[i];
		a[i] = s + b * i;
		const z = a[i];
		a[i] = b * s;
		a[0] = s; a[1] = b;
		return [x, y, z, a[0], a[1] === b, a[2], (b >> 1) + (s >> 2), (s >> 1) + (b >> 2)];
	}
	const out = [];
	for (const b of [3, 5.5, { valueOf() { return 5; } }, "2"]) {
		out.push(store([1.5, 2.5, 3.5], 2, b, 4), store([0, 0, 0], 2, b, "8"));
	}
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	42, -2, 10, 4, true, 12, 2, 2,
	78, 2, "86", "8", true, 24, 3, 4,
	132, -7, 15, 4, true, 22, 3, 3,
	253, -3, "811", "8", true, 44, 4, 5,
	110, -6, 14, 4, true, 20, 3, 3,
	210, -2, "810", "8", true, 40, 4, 5,
	20, 0, 8, 4, true, 8, 2, 2,
	36, 4, "84", "8", true, 16, 3, 4,
]);

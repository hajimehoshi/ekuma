// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "sum += a[0] and a[1] + sum add in the order of the operands"
---*/

const results = (function() {
	function add(a, sum) {
		sum += a[0];
		sum = a[1] + sum;
		return sum;
	}
	const a = [];
	a[0] = 1;
	a[1] = 2.5;
	const out = [add(a, 3), add(a, "x")];
	a[1] = "y";
	out.push(add(a, 3));
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	6.5, "2.5x1", "y4",
]);

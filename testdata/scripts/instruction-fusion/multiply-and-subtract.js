// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "c - a * b of numbers and BigInts, and a TypeError for a mix of them"
---*/

const results = (function() {
	function mulSub(a, b, c) {
		return c - a * b;
	}
	const out = [];
	out.push(
		mulSub(3, 4, 20),
		mulSub(1.5, 2.5, 10.25),
		mulSub(-3, 7, 5),
		mulSub(0, -1, 0),
		mulSub(NaN, 2, 10),
		mulSub(Infinity, 2, 10),
		mulSub(2, 3, Infinity),
	);
	out.push(
		mulSub(3n, 4n, 20n),
		mulSub(-5n, 7n, 2n),
		mulSub(1n << 70n, 3n, 1n << 72n),
		mulSub(100000000000000000000n, 200000000000000000000n, 5n),
	);
	try {
		mulSub(2n, 3n, 10);
	} catch (e) {
		out.push(e.name);
	}
	try {
		mulSub(2, 3, 10n);
	} catch (e) {
		out.push(e.name);
	}
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	8, 6.5, 26, 0, NaN, -Infinity, Infinity, 8n, 37n, 1180591620717411303424n,
	-19999999999999999999999999999999999999995n, "TypeError", "TypeError",
]);

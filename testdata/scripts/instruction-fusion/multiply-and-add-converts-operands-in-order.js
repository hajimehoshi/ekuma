// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a * b + c, c + a * b and c - a * b convert each operand once, the factors in order"
---*/

const results = (function() {
	function mulAdd(a, b, c) { return a * b + c; }
	function mulAddRight(a, b, c) { return c + a * b; }
	function mulSub(a, b, c) { return c - a * b; }
	const log = [];
	const mk = (tag, val) => ({ valueOf() { log.push(tag); return val; } });
	const out = [];
	for (let i = 0; i < 3; i++) {
		out.push(mulAdd(mk("a", 2), mk("b", 3), mk("c", 4)));
		out.push(mulAddRight(mk("d", 5), mk("e", 6), mk("f", 7)));
		out.push(mulSub(mk("g", 2), mk("h", 4), mk("i", 20)));
		out.push(mulAdd(2, 3, "x"));
		out.push(mulAdd(100000000000000000000n, 3n, 5n));
		out.push(mulSub(100000000000000000000n, 2n, 500000000000000000000n));
	}
	return [out, log];
})();

assert.compareArray(results.flat(Infinity), [
	10, 37, 12, "6x", 300000000000000000005n, 300000000000000000000n, 10, 37, 12, "6x",
	300000000000000000005n, 300000000000000000000n, 10, 37, 12, "6x", 300000000000000000005n,
	300000000000000000000n,
	"a", "b", "c", "d", "e", "f", "g", "h", "i", "a", "b", "c", "d", "e", "f", "g", "h", "i", "a", "b",
	"c", "d", "e", "f", "g", "h", "i",
]);

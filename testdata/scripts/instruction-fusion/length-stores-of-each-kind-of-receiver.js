// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a function that stores the length truncates and extends arrays, and stores to a property of other objects"
flags: [noStrict]
---*/

const results = (function() {
	function setLen(x, n) { x.length = n; return x.length; }
	const integers = [];
	const numbers = [];
	const holey = [];
	const mixed = [];
	for (let i = 0; i < 120; i++) {
		integers[i] = i;
		numbers[i] = i + 0.5;
		if (i % 10 === 9) holey[i] = i;
		mixed[i] = i % 3 === 0 ? { v: i } : i;
	}
	const out = [];
	for (let i = 119; i >= 0; i--) {
		setLen(integers, i);
		setLen(numbers, i);
		setLen(holey, i);
		setLen(mixed, i);
	}
	out.push(integers.length, numbers.length, holey.length, mixed.length);
	const a = [1, 2, 3, { x: 4 }, 5, 6];
	out.push(setLen(a, 2), a[2], setLen(a, 5), a.length);
	const o1 = { length: 1 };
	const o2 = { a: 0, length: 2 };
	let setterCalls = 0;
	const withSetter = { set length(v) { setterCalls += v; }, get length() { return setterCalls; } };
	for (let iter = 0; iter < 3; iter++) {
		out.push(setLen(o1, iter + 10), setLen(o2, iter + 20), setLen(withSetter, iter + 1));
	}
	const frozen = [1, 2, 3];
	Object.defineProperty(frozen, "length", { writable: false });
	out.push(setLen(frozen, 1));
	let rangeErrs = 0;
	for (const bad of [-1, 1.5, NaN]) {
		try { setLen([1, 2], bad); } catch (e) { if (e instanceof RangeError) rangeErrs++; }
	}
	out.push(rangeErrs);
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	0, 0, 0, 0, 2, undefined, 5, 5, 10, 20, 1, 11, 21, 3, 12, 22, 6, 3, 3,
]);

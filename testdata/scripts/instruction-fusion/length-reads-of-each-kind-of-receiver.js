// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a function that returns the length reads arrays, strings, typed arrays, getters and objects of many shapes"
---*/

const results = (function() {
	function getLen(x) { return x.length; }
	const arr = [1, 2, 3, 4];
	const ascii = "hello";
	const nonAscii = "h\u00e9llo\u{1F600}";
	const i32 = new Int32Array(7);
	const u8 = new Uint8Array(11);
	const shapes = [
		{ length: 10 },
		{ a: 1, length: 20 },
		{ b: 1, length: 30 },
		{ c: 1, length: 40 },
		{ d: 1, length: 50 },
		{ e: 1, length: 60 },
		{ f: 1, length: 70 },
		{ g: 1, length: 80 },
		{ h: 1, length: 90 },
		{ i: 1, length: 100 },
	];
	const withGetter = { get length() { return 777; } };
	const out = [];
	for (let iter = 0; iter < 3; iter++) {
		out.push(getLen(arr), getLen(ascii), getLen(nonAscii), getLen(i32), getLen(u8), getLen(withGetter));
		for (const s of shapes) {
			out.push(getLen(s));
		}
	}
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	4, 5, 7, 7, 11, 777, 10, 20, 30, 40, 50, 60, 70, 80, 90, 100, 4, 5, 7, 7, 11, 777, 10, 20, 30, 40, 50,
	60, 70, 80, 90, 100, 4, 5, 7, 7, 11, 777, 10, 20, 30, 40, 50, 60, 70, 80, 90, 100,
]);

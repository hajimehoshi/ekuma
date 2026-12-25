// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "reads, updates, for-in and Array.prototype methods see a value and a getter that Object.prototype has at the indices of holes"
flags: [noStrict]
---*/

const results = (() => {
	let out;
	let reads = 0;
	Object.defineProperty(Object.prototype, 1, {
		value: 42,
		writable: true,
		enumerable: true,
		configurable: true,
	});
	Object.defineProperty(Object.prototype, 3, {
		get() {
			reads++;
			return 7;
		},
		enumerable: true,
		configurable: true,
	});
	try {
		function exercise(a) {
			const read1 = a[1];
			const read3 = a[3];
			a[1] += 10;
			a[3] += 2;
			let keys = "";
			for (const k in a) keys += k + " ";
			return [
				read1,
				read3,
				a[1],
				a[3],
				a.length,
				keys,
				a.join(","),
				a.slice(0, 5),
				a.indexOf(42),
				a.includes(7),
			];
		}
		const rows = {};
		for (let iter = 0; iter < 4; iter++) {
			rows["row" + iter] = exercise([1, , 3, , 5]);
		}
		const sparse = { 0: 10, 2: 30, length: 5 };
		out = [
			...Object.values(rows),
			Array.prototype.join.call(sparse, "|"),
			Array.prototype.slice.call(sparse, 0, 5),
			Array.prototype.indexOf.call(sparse, 42),
			Array.prototype.includes.call(sparse, 7),
		];
	} finally {
		delete Object.prototype[1];
		delete Object.prototype[3];
	}
	return [...out, reads];
})();

assert.compareArray(results.flat(Infinity), [
	42, 7, 52, 7, 5, "0 1 2 4 3 ", "1,52,3,7,5", 1, 52, 3, 7, 5, -1, true,
	42, 7, 52, 7, 5, "0 1 2 4 3 ", "1,52,3,7,5", 1, 52, 3, 7, 5, -1, true,
	42, 7, 52, 7, 5, "0 1 2 4 3 ", "1,52,3,7,5", 1, 52, 3, 7, 5, -1, true,
	42, 7, 52, 7, 5, "0 1 2 4 3 ", "1,52,3,7,5", 1, 52, 3, 7, 5, -1, true,
	"10|42|30|7|",
	10, 42, 30, 7,
	1, true, 31,
]);

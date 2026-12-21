// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "toReversed, toSpliced and with copy dense arrays, read holes through the prototype, and keep the length read before an argument conversion shortens the array, and Array.from reads an array-like that is not iterable"
---*/

const dense = [1, 2, 3, 4, 5];
assert.compareArray(dense.toReversed(), [5, 4, 3, 2, 1]);
assert.compareArray(dense.toSpliced(1, 1, 20, 21), [1, 20, 21, 3, 4, 5]);
assert.compareArray(dense.toSpliced(1, 3, 99), [1, 99, 5]);
assert.compareArray(dense.toSpliced(0, 5), []);
assert.compareArray(dense.with(-2, 40), [1, 2, 3, 40, 5]);

const holed = Object.setPrototypeOf([1, , 3], Object.assign(Object.create(Array.prototype), {1: 22}));
assert.compareArray(holed.toReversed(), [3, 22, 1]);
assert.compareArray(holed.toSpliced(0, 0), [1, 22, 3]);
assert.compareArray(holed.with(0, 11), [11, 22, 3]);

const shortenedByWith = [1, 2, 3];
assert.compareArray(shortenedByWith.with({
	valueOf() {
		shortenedByWith.length = 1;
		return 2;
	},
}, 9), [1, undefined, 9]);
const shortenedByToSpliced = [1, 2, 3];
assert.compareArray(shortenedByToSpliced.toSpliced({
	valueOf() {
		shortenedByToSpliced.length = 1;
		return 1;
	},
}, 0, 8), [1, 8, undefined, undefined]);

assert.compareArray(Array.from({length: 4, 0: "a", 2: "c"}, (v, i) => (v ?? "_") + i), ["a0", "_1", "c2", "_3"]);

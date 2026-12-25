// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "for (const [a, b] of pairs) reads integers, fractions, -0, strings and short arrays, and calls a replaced Array.prototype[Symbol.iterator]"
---*/

let sum = 0;
for (const [a, b] of [[1, 2], [3, 4], [5.5, 6.5]]) {
	sum += a * 10 + b;
}
assert.sameValue(sum, 107.5);

const integers = [];
for (let i = 0; i < 200; i++) integers.push(i + 10);
const fractions = [];
for (let i = 0; i < 20; i++) fractions.push(i + 0.5);
const negativeZero = [];
for (let i = 0; i < 20; i++) negativeZero.push(i === 0 ? -0 : i);
const out = [];
for (const [a, b] of [integers, fractions, negativeZero, [7, 8], ["k", "v"], [99]]) {
	out.push(a, b);
}
assert.compareArray(out, [10, 11, 0.5, 1.5, -0, 1, 7, 8, "k", "v", 99, undefined]);

const iterator = Array.prototype[Symbol.iterator];
const pairs = [[1, 2], [3, 4]];
let calls = 0;
sum = 0;
Array.prototype[Symbol.iterator] = function() {
	calls++;
	if (this === pairs) return iterator.call(this);
	let i = 0;
	return {
		next: () => i < this.length ? { value: this[i++] * 100, done: false } : { value: undefined, done: true },
	};
};
try {
	for (const [a, b] of pairs) {
		sum += a + b;
	}
} finally {
	Array.prototype[Symbol.iterator] = iterator;
}
assert.sameValue(sum, 1000);
assert.sameValue(calls, 3);

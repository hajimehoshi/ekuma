// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.prototype.at, lastIndexOf and shift read each kind of element, holes through the prototype, and convert the index"
---*/

const ints = [];
for (let i = 0; i < 200; i++) ints.push(i);
const nums = [];
for (let i = 0; i < 200; i++) nums.push(i + 0.5);

for (let i = 0; i < 10; i++) {
	assert.sameValue(ints.at(0), 0);
	assert.sameValue(ints.at(-1), 199);
	assert.sameValue(ints.at(200), undefined);
	assert.sameValue(ints.at(-201), undefined);
	assert.sameValue(ints.at(undefined), 0);
	assert.sameValue(ints.at(NaN), 0);
	assert.sameValue(ints.at(1.9), 1);
	assert.sameValue(ints.at(-1.9), 199);
	assert.sameValue(ints.at(Infinity), undefined);
	assert.sameValue(ints.at(-Infinity), undefined);
	assert.sameValue(ints.at("5"), 5);
	assert.sameValue(ints.at({ valueOf() { return -2; } }), 198);
}
const holeArr = [10, , 30];
Array.prototype[1] = 20;
try {
	assert.sameValue(holeArr.at(1), 20);
} finally {
	delete Array.prototype[1];
}
const proxyAt = new Proxy([7, 8, 9], {
	get(t, p, r) { return p === "1" ? 88 : Reflect.get(t, p, r); }
});
assert.sameValue(proxyAt.at(1), 88);

for (let i = 0; i < 10; i++) {
	assert.sameValue(ints.lastIndexOf(199), 199);
	assert.sameValue(ints.lastIndexOf(0), 0);
	assert.sameValue(ints.lastIndexOf(-0), 0);
	assert.sameValue(ints.lastIndexOf(999), -1);
	assert.sameValue(nums.lastIndexOf(199.5), 199);
	assert.sameValue(nums.lastIndexOf(NaN), -1);
	assert.sameValue([].lastIndexOf(1), -1);
	assert.sameValue(["a", "b", "a"].lastIndexOf("a"), 2);
	assert.sameValue(["a", "b", "a"].lastIndexOf("a", 1), 0);
}
Array.prototype[1] = 20;
try {
	assert.sameValue(holeArr.lastIndexOf(20), 1);
} finally {
	delete Array.prototype[1];
}

const shiftEmpty = [];
assert.sameValue(shiftEmpty.shift(), undefined);
assert.sameValue(shiftEmpty.length, 0);
const shiftInts = ints.slice();
for (let i = 0; i < 200; i++) {
	assert.sameValue(shiftInts.shift(), i);
}
assert.sameValue(shiftInts.shift(), undefined);
assert.sameValue(shiftInts.length, 0);
// Every evaluation of the literal creates an array with all its elements.
for (let i = 0; i < 5; i++) {
	const lit = [10, 20, 30];
	assert.sameValue(lit.shift(), 10);
	assert.sameValue(lit.length, 2);
	assert.sameValue(lit[0], 20);
}
Array.prototype[0] = 77;
try {
	const h = [, 2];
	assert.sameValue(h.shift(), 77);
	assert.compareArray(h, [2]);
} finally {
	delete Array.prototype[0];
}

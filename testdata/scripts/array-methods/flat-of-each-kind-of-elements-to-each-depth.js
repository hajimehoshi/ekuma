// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.prototype.flat keeps the values of integers, other numbers, -0 and mixed elements, skips holes, and stops at the depth"
---*/

// The elements that expected lacks are holes.
function assertElements(actual, expected) {
	assert.sameValue(actual.length, expected.length);
	for (let i = 0; i < expected.length; i++) {
		assert.sameValue(Object.hasOwn(actual, i), Object.hasOwn(expected, i));
		assert.sameValue(actual[i], expected[i]);
	}
}

const nestedInts = [];
const wantInts = [];
for (let i = 0; i < 64; i++) {
	nestedInts.push([i * 4, i * 4 + 1, i * 4 + 2, i * 4 + 3]);
	wantInts.push(i * 4, i * 4 + 1, i * 4 + 2, i * 4 + 3);
}
const flatInts = nestedInts.flat();
assertElements(flatInts, wantInts);

const nestedFloats = [[-0, 0.5]];
const wantFloats = [-0, 0.5];
for (let i = 1; i < 32; i++) {
	nestedFloats.push([i + 0.25, i + 0.75]);
	wantFloats.push(i + 0.25, i + 0.75);
}
const flatFloats = nestedFloats.flat();
assertElements(flatFloats, wantFloats);

const flatMixed = [1, ["a", 2], [true, null, undefined], { k: 3 }].flat();
assert.sameValue(flatMixed.length, 7);
assert.sameValue(flatMixed[0], 1);
assert.sameValue(flatMixed[1], "a");
assert.sameValue(flatMixed[2], 2);
assert.sameValue(flatMixed[3], true);
assert.sameValue(flatMixed[4], null);
assert.sameValue(flatMixed[5], undefined);
assert.sameValue(flatMixed[6].k, 3);

assertElements([[], [], []].flat(), []);
assertElements([].flat(), []);

const deep = [1, [2, [3, [4]]]];
assertElements(deep.flat(0).map(x => Array.isArray(x) ? "arr" : x), [1, "arr"]);
assertElements(deep.flat(-5).map(x => Array.isArray(x) ? "arr" : x), [1, "arr"]);
assertElements(deep.flat(NaN).map(x => Array.isArray(x) ? "arr" : x), [1, "arr"]);
assertElements(deep.flat(2).map(x => Array.isArray(x) ? "arr" : x), [1, 2, 3, "arr"]);
assertElements(deep.flat(3), [1, 2, 3, 4]);
assertElements(deep.flat(Infinity), [1, 2, 3, 4]);

let deepChain = [];
const wantDeepInts = [];
for (let i = 0; i < 160; i++) {
	wantDeepInts.push(i);
}
for (let i = 159; i >= 0; i--) {
	deepChain = [i, deepChain];
}
const flatDeepInts = deepChain.flat(Infinity);
assertElements(flatDeepInts, wantDeepInts);

// Holes of both the outer and the inner arrays are skipped.
const sparseOuter = new Array(100);
sparseOuter[2] = [10, , 20];
sparseOuter[50] = [, 30];
sparseOuter[99] = 40;
const flatSparse = sparseOuter.flat();
assertElements(flatSparse, [10, 20, 30, 40]);

// Inner arrays that are long.
{
	const ints1 = [];
	const ints2 = [];
	for (let i = 0; i < 150; i++) {
		ints1.push(i);
		ints2.push(i + 150);
	}
	const nums = [];
	for (let i = 0; i < 150; i++) nums.push(i + 0.5);

	const flatInts = [ints1, ints2].flat();
	assert.sameValue(flatInts.length, 300);
	assert.sameValue(flatInts[0], 0);
	assert.sameValue(flatInts[299], 299);

	const flatMixedNum = [ints1, nums].flat();
	assert.sameValue(flatMixedNum.length, 300);
	assert.sameValue(flatMixedNum[149], 149);
	assert.sameValue(flatMixedNum[150], 0.5);

	const flatMixedObj = [ints1, ["x", "y"]].flat();
	assert.sameValue(flatMixedObj.length, 152);
	assert.sameValue(flatMixedObj[150], "x");
	assert.sameValue(flatMixedObj[151], "y");

	const flatZero = ints1.flat(0);
	assert.sameValue(flatZero.length, 150);
	assert.sameValue(flatZero[149], 149);

	const flatHoley = [[1, , 3], [4, 5]].flat();
	assert.compareArray(flatHoley, [1, 3, 4, 5]);
}

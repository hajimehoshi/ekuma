// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.prototype.flatMap flattens the arrays that the callback returns by one level, and visits no holes"
---*/

// The elements that expected lacks are holes.
function assertElements(actual, expected) {
	assert.sameValue(actual.length, expected.length);
	for (let i = 0; i < expected.length; i++) {
		assert.sameValue(Object.hasOwn(actual, i), Object.hasOwn(expected, i));
		assert.sameValue(actual[i], expected[i]);
	}
}

const srcInts = [];
for (let i = 0; i < 100; i++) srcInts.push(i);
const flatMapInts = srcInts.flatMap(x => [x, x + 100]);
const wantFMInts = [];
for (let i = 0; i < 100; i++) wantFMInts.push(i, i + 100);
assertElements(flatMapInts, wantFMInts);

const srcFloats = [];
for (let i = 0; i < 20; i++) srcFloats.push(i);
const flatMapFloats = srcFloats.flatMap(x => x === 0 ? [-0, 0.5] : [x + 0.25, x + 0.75]);
const wantFMFloats = [-0, 0.5];
for (let i = 1; i < 20; i++) wantFMFloats.push(i + 0.25, i + 0.75);
assertElements(flatMapFloats, wantFMFloats);

// Array-like objects are not flattened.
const arrayLikeVal = { 0: "a", 1: "b", length: 2 };
const flatMapMixed = [1, 2, 3, 4].flatMap(x => {
	if (x === 1) return "str";
	if (x === 2) return [10, [20]];
	if (x === 3) return arrayLikeVal;
	return null;
});
assert.sameValue(flatMapMixed.length, 5);
assert.sameValue(flatMapMixed[0], "str");
assert.sameValue(flatMapMixed[1], 10);
assert.sameValue(Array.isArray(flatMapMixed[2]), true);
assert.sameValue(flatMapMixed[2][0], 20);
assert.sameValue(flatMapMixed[3], arrayLikeVal);
assert.sameValue(flatMapMixed[4], null);

const sparseFM = new Array(5);
sparseFM[1] = 10;
sparseFM[3] = 30;
const fmCtx = { add: 5 };
const fmSeen = [];
const flatMapSparse = sparseFM.flatMap(function (v, i, self) {
	assert.sameValue(this, fmCtx);
	assert.sameValue(self, sparseFM);
	fmSeen.push(i);
	const r = new Array(3);
	r[0] = v + this.add;
	r[2] = v + this.add + 1;
	return r;
}, fmCtx);
assertElements(fmSeen, [1, 3]);
assertElements(flatMapSparse, [15, 16, 35, 36]);

const flatMapScalar = srcInts.flatMap(x => x * 2);
const wantFMScalar = srcInts.map(x => x * 2);
assertElements(flatMapScalar, wantFMScalar);

const longInts1 = [];
const longInts2 = [];
for (let i = 0; i < 150; i++) {
	longInts1.push(i);
	longInts2.push(i + 150);
}

const flatMapLong = [0, 1].flatMap(k => k === 0 ? longInts1 : longInts2);
assert.sameValue(flatMapLong.length, 300);
assert.sameValue(flatMapLong[0], 0);
assert.sameValue(flatMapLong[299], 299);

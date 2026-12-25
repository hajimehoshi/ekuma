// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array and Array.of create arrays of short and long argument lists, also for a subclass"
---*/

const ints = [];
const nums = [];
for (let i = 0; i < 200; i++) {
	ints.push(i);
	nums.push(i + 0.5);
}
const ctorSmall = Array(1, 2, 3, 4);
assert.sameValue(ctorSmall.length, 4);
assert.sameValue(ctorSmall[0], 1);
assert.sameValue(ctorSmall[3], 4);
const ofSmall = Array.of("a", "b", "c");
assert.sameValue(ofSmall.length, 3);
assert.sameValue(ofSmall[0], "a");
assert.sameValue(ofSmall[2], "c");
const ofEmpty = Array.of();
assert.sameValue(ofEmpty.length, 0);
const ctorInts = Array(...ints);
const ofInts = Array.of(...ints);
const ofNums = Array.of(...nums);
const ofMixed = Array.of(...ints, "tail");
assert.sameValue(ctorInts.length, 200);
assert.sameValue(ctorInts[199], 199);
assert.sameValue(ofInts.length, 200);
assert.sameValue(ofNums[199], 199.5);
assert.sameValue(ofMixed[200], "tail");
class SubArray extends Array {}
const subCtor = new SubArray(10, 20, 30);
const subOf = SubArray.of(10, 20, 30);
assert.sameValue(subCtor instanceof SubArray, true);
assert.sameValue(subCtor.length, 3);
assert.sameValue(subOf instanceof SubArray, true);
assert.sameValue(subOf[2], 30);

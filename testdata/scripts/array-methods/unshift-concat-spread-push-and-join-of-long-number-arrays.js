// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "unshift, concat, spread, push and join keep the values of long arrays of numbers when they add integers, -0, other numbers or strings"
---*/

const unshiftInts = [];
for (let i = 0; i < 200; i++) unshiftInts.push(i);
assert.sameValue(unshiftInts.unshift(-2, -1), 202);
assert.sameValue(unshiftInts[0], -2);
assert.sameValue(unshiftInts[2], 0);
assert.sameValue(unshiftInts.unshift(), 202);

const unshiftNegZero = [];
for (let i = 0; i < 200; i++) unshiftNegZero.push(i);
unshiftNegZero.unshift(-0, 1.5);
assert.sameValue(unshiftNegZero[0], -0);
assert.sameValue(unshiftNegZero[1], 1.5);
assert.sameValue(unshiftNegZero[2], 0);

const unshiftNums = [];
for (let i = 0; i < 200; i++) unshiftNums.push(i + 0.5);
unshiftNums.unshift(-0.5);
assert.sameValue(unshiftNums.length, 201);
assert.sameValue(unshiftNums[0], -0.5);
assert.sameValue(unshiftNums[1], 0.5);

const unshiftString = [];
for (let i = 0; i < 200; i++) unshiftString.push(i);
unshiftString.unshift("x");
assert.sameValue(unshiftString.length, 201);
assert.sameValue(unshiftString[0], "x");
assert.sameValue(unshiftString[1], 0);

const ints = [];
for (let i = 0; i < 200; i++) ints.push(i);
const nums = [];
for (let i = 0; i < 200; i++) nums.push(i + 0.5);

const shortHead = [];
shortHead.push(10, 20);
const concatShortAndInts = shortHead.concat(ints);
assert.sameValue(concatShortAndInts.length, 202);
assert.sameValue(concatShortAndInts[0], 10);
assert.sameValue(concatShortAndInts[2], 0);
const concatStringsAndInts = ["a", "b"].concat(ints);
assert.sameValue(concatStringsAndInts.length, 202);
assert.sameValue(concatStringsAndInts[0], "a");
assert.sameValue(concatStringsAndInts[2], 0);
const shortTail = [];
shortTail.push(1000, 1001);
const concatIntsAndShort = ints.concat(shortTail);
assert.sameValue(concatIntsAndShort.length, 202);
assert.sameValue(concatIntsAndShort[200], 1000);
assert.sameValue(concatIntsAndShort[201], 1001);
const concatIntsAndNumbers = ints.concat(999, 1000);
assert.sameValue(concatIntsAndNumbers.length, 202);
assert.sameValue(concatIntsAndNumbers[200], 999);
assert.sameValue(concatIntsAndNumbers[201], 1000);
const concatShortAndNums = [1, 2].concat(nums);
assert.sameValue(concatShortAndNums.length, 202);
assert.sameValue(concatShortAndNums[2], 0.5);

// concat writes from index 0 even if the species returns an array with elements.
class PrePopulatedSpecies extends Array {
	static get [Symbol.species]() {
		return function () { return [99, 98, 97]; };
	}
}
const sp = new PrePopulatedSpecies(10, 20);
const spRes = sp.concat(30);
assert.compareArray(spRes, [10, 20, 30]);

const spreadInts = [1, 2, ...ints];
assert.sameValue(spreadInts.length, 202);
assert.sameValue(spreadInts[0], 1);
assert.sameValue(spreadInts[2], 0);
const spreadNegZero = [-0, ...ints];
assert.sameValue(spreadNegZero[0], -0);
assert.sameValue(spreadNegZero[1], 0);
const pushInts = [];
pushInts.push(1, 2);
pushInts.push(...ints);
assert.sameValue(pushInts.length, 202);
assert.sameValue(pushInts[2], 0);

const joinedInts = ints.join(",");
assert.sameValue(joinedInts.startsWith("0,1,2,3,4,"), true);
assert.sameValue(joinedInts.endsWith(",198,199"), true);
const joinedNums = nums.join(":");
assert.sameValue(joinedNums.startsWith("0.5:1.5:2.5:"), true);
assert.sameValue(joinedNums.endsWith(":198.5:199.5"), true);
const joinedNonASCII = ints.slice(0, 3).join("・");
assert.sameValue(joinedNonASCII, "0・1・2");

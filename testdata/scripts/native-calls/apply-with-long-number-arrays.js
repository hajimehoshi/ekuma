// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Function.prototype.apply and Reflect.apply pass every element of long arrays of numbers, also in tail position and to native and bound functions"
---*/

const ints = [];
for (let i = 0; i < 200; i++) ints.push(i);
const nums = [];
for (let i = 0; i < 200; i++) nums.push(i + 0.5);

function sum() {
	let s = 0;
	for (let i = 0; i < arguments.length; i++) s += arguments[i];
	return s;
}
function tailApply(fn, arr) {
	return fn.apply(null, arr);
}
function tailReflectApply(fn, arr) {
	return Reflect.apply(fn, null, arr);
}

const wantInts = 199 * 200 / 2;
const wantNums = wantInts + 200 * 0.5;
assert.sameValue(sum.apply(null, ints), wantInts);
assert.sameValue(Reflect.apply(sum, null, ints), wantInts);
assert.sameValue(tailApply(sum, ints), wantInts);
assert.sameValue(tailReflectApply(sum, ints), wantInts);
assert.sameValue(Math.max.apply(null, ints), 199);

assert.sameValue(sum.apply(null, nums), wantNums);
assert.sameValue(Reflect.apply(sum, null, nums), wantNums);
assert.sameValue(tailApply(sum, nums), wantNums);
assert.sameValue(tailReflectApply(sum, nums), wantNums);

const boundSum = sum.bind(null, 1000);
assert.sameValue(boundSum.apply(null, ints), wantInts + 1000);

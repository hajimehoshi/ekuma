// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "splice of an array of integers deletes, replaces and inserts integers, -0, fractions, large numbers and strings"
---*/

const integers = [];
for (let i = 0; i < 200; i++) integers.push(i);
function makeIntegers() {
	return integers.slice();
}

// Deletions.
const delArr = makeIntegers();
const del1 = delArr.splice(10, 1);
assert.sameValue(del1.length, 1);
assert.sameValue(del1[0], 10);
assert.sameValue(delArr.length, 199);
assert.sameValue(delArr[10], 11);
const del16 = delArr.splice(10, 16);
assert.sameValue(del16.length, 16);
assert.sameValue(del16[0], 11);
assert.sameValue(del16[15], 26);
assert.sameValue(delArr[10], 27);
const del20 = delArr.splice(10, 20);
assert.sameValue(del20.length, 20);
assert.sameValue(del20[0], 27);
assert.sameValue(del20[19], 46);
assert.sameValue(delArr[10], 47);
const shrinkArr = makeIntegers();
shrinkArr.splice(0, 180);
assert.sameValue(shrinkArr.length, 20);
assert.sameValue(shrinkArr[0], 180);
assert.sameValue(shrinkArr[19], 199);

// Replacement and insertion of integers.
const insInt = makeIntegers();
const insRem = insInt.splice(10, 1, 99);
assert.sameValue(insRem.length, 1);
assert.sameValue(insRem[0], 10);
assert.sameValue(insInt.length, 200);
assert.sameValue(insInt[10], 99);
assert.sameValue(insInt[11], 11);
insInt.splice(10, 0, -2147483648, 0, 2147483647);
assert.sameValue(insInt.length, 203);
assert.sameValue(insInt[10], -2147483648);
assert.sameValue(insInt[11], 0);
assert.sameValue(insInt[12], 2147483647);
assert.sameValue(insInt[13], 99);
const growInt = makeIntegers();
const extra = makeIntegers();
growInt.splice(50, 2, ...extra);
assert.sameValue(growInt.length, 398);
assert.sameValue(growInt[49], 49);
assert.sameValue(growInt[50], 0);
assert.sameValue(growInt[249], 199);
assert.sameValue(growInt[250], 52);

// Insertion of -0.
const negZero = makeIntegers();
negZero.splice(10, 0, -0);
assert.sameValue(negZero.length, 201);
assert.sameValue(negZero[10], -0);
assert.sameValue(1 / negZero[10], -Infinity);
assert.sameValue(negZero[9], 9);
assert.sameValue(negZero[11], 10);

// Insertion of a fraction and of a number beyond the 32-bit integers.
const floatIns = makeIntegers();
floatIns.splice(10, 0, 1.5);
assert.sameValue(floatIns.length, 201);
assert.sameValue(floatIns[10], 1.5);
assert.sameValue(floatIns[11], 10);
const overInt = makeIntegers();
overInt.splice(10, 1, 2147483648);
assert.sameValue(overInt.length, 200);
assert.sameValue(overInt[10], 2147483648);
assert.sameValue(overInt[11], 11);

// Insertion of strings.
const strIns = makeIntegers();
const strRem = strIns.splice(10, 1, "x", "y", "z");
assert.sameValue(strRem.length, 1);
assert.sameValue(strRem[0], 10);
assert.sameValue(strIns.length, 202);
assert.sameValue(strIns[10], "x");
assert.sameValue(strIns[12], "z");
assert.sameValue(strIns[13], 11);

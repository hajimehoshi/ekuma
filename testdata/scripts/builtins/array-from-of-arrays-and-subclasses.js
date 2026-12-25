// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.from copies arrays through their iterator, reads holes as undefined, and creates an instance of its receiver"
---*/

const ints = [];
for (let i = 0; i < 200; i++) ints.push(i);
const nums = [];
for (let i = 0; i < 200; i++) nums.push(i + 0.25);

const copyInts = Array.from(ints);
const copyNums = Array.from(nums);
assert.sameValue(copyInts === ints, false);
assert.sameValue(copyInts.length, 200);
assert.sameValue(copyInts[199], 199);
assert.sameValue(copyNums === nums, false);
assert.sameValue(copyNums.length, 200);
assert.sameValue(copyNums[199], 199.25);
copyInts[0] = 999;
assert.sameValue(ints[0], 0);

const empty = Array.from([]);
assert.sameValue(empty.length, 0);

const shortDense = Array.from(["a", "b", "c"]);
assert.compareArray(shortDense, ["a", "b", "c"]);

const holey = [1, , 3];
const fromHoley = Array.from(holey);
assert.sameValue(fromHoley.length, 3);
assert.sameValue(1 in fromHoley, true);
assert.sameValue(fromHoley[1], undefined);

class Sub extends Array {}
const sub = new Sub(1, 2, 3);
const fromSub = Array.from(sub);
assert.sameValue(fromSub instanceof Sub, false);
assert.compareArray(fromSub, [1, 2, 3]);
const subFrom = Sub.from(ints);
assert.sameValue(subFrom instanceof Sub, true);
assert.sameValue(subFrom.length, 200);

const mapped = Array.from(ints, x => x * 2);
assert.sameValue(mapped.length, 200);
assert.sameValue(mapped[10], 20);

// A replaced next method of the array iterators is called.
const iteratorProto = Object.getPrototypeOf([][Symbol.iterator]());
const origNext = iteratorProto.next;
let nextCalls = 0;
iteratorProto.next = function() {
	nextCalls++;
	return origNext.call(this);
};
try {
	const viaCustomNext = Array.from([10, 20]);
	assert.compareArray(viaCustomNext, [10, 20]);
	assert.sameValue(nextCalls, 3);
} finally {
	iteratorProto.next = origNext;
}

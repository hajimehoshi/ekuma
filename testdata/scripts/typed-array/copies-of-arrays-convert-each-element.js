// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "new TypedArray, TypedArray.from and TypedArray.prototype.set convert the elements of arrays of numbers and of mixed values for each element type"
---*/

const ints = [];
for (let i = 0; i < 200; i++) ints.push(i - 50);
ints.push(-2147483648, 2147483647, 255, 256, -1, 0, 127, 128, -128, -129, 32767, -32768, 65535, 65536);

const nums = [];
for (let i = 0; i < 140; i++) nums.push(i + 0.5);
nums.push(
	NaN, Infinity, -Infinity, -0, +0,
	-0.5, 0.5, 1.5, 2.5, 254.5, 255.5, 256.5, -1.5,
	1e20, -1e20, 4294967296 + 5, -4294967296 - 5,
	2147483647.9, -2147483648.9, 65504, 65520
);

const ctors = [
	Int8Array, Uint8Array, Uint8ClampedArray,
	Int16Array, Uint16Array,
	Int32Array, Uint32Array,
	Float16Array, Float32Array, Float64Array,
];

// Each way to copy an array converts its elements as separate assignments do.
for (const Ctor of ctors) {
	for (const [label, src] of [["ints", ints], ["nums", nums]]) {
		const ref = new Ctor(src.length);
		for (let i = 0; i < src.length; i++) ref[i] = src[i];

		const fromCtor = new Ctor(src);
		assert.compareArray(fromCtor, ref, Ctor.name + " ctor " + label);

		const fromStatic = Ctor.from(src);
		assert.compareArray(fromStatic, ref, Ctor.name + ".from " + label);

		const fromSet = new Ctor(src.length);
		fromSet.set(src);
		assert.compareArray(fromSet, ref, Ctor.name + ".set " + label);

		const fromSetOffset = new Ctor(src.length + 5);
		fromSetOffset.set(src, 3);
		assert.compareArray(fromSetOffset.subarray(3, 3 + src.length), ref, Ctor.name + ".set offset " + label);
	}
}

// The elements are read before the first conversion, which changes the source.
{
	const arr = [10, 20, { valueOf() { arr[3] = 999; arr.length = 0; return 30; } }, 40];
	const ta = new Int32Array(arr);
	assert.compareArray(ta, [10, 20, 30, 40]);
}
{
	const arr = [10, 20, { valueOf() { arr[3] = 999; arr.length = 0; return 30; } }, 40];
	const ta = Int32Array.from(arr);
	assert.compareArray(ta, [10, 20, 30, 40]);
}
{
	const arr = [1, "2", true, null, undefined, "3.5"];
	const ta = new Float64Array(arr);
	assert.sameValue(ta.length, 6);
	assert.sameValue(ta[0], 1);
	assert.sameValue(ta[1], 2);
	assert.sameValue(ta[2], 1);
	assert.sameValue(ta[3], 0);
	assert.sameValue(Number.isNaN(ta[4]), true);
	assert.sameValue(ta[5], 3.5);
	const taSet = new Float64Array(arr.length);
	taSet.set(arr);
	assert.compareArray(taSet, ta, "boxed mixed set");
}

{
	const bi = new BigInt64Array([1n, -2n, 3n]);
	assert.compareArray(bi, [1n, -2n, 3n]);
	const bu = BigUint64Array.from([1n, 2n, 3n]);
	assert.sameValue(bu.length, 3);
	assert.sameValue(bu[0], 1n);
	assert.sameValue(bu[2], 3n);
	assert.throws(TypeError, () => new BigInt64Array([1, 2, 3]));
	assert.throws(TypeError, () => BigInt64Array.from([1, 2, 3]));
}

// TypedArray.from reads the source before it calls the constructor.
{
	const src = [1, 2, 3, 4];
	class SubInt32 extends Int32Array {
		constructor(len) {
			super(len);
			src[0] = 999;
		}
	}
	const sub = SubInt32.from(src);
	assert.sameValue(sub instanceof SubInt32, true);
	assert.sameValue(sub[0], 1);
	assert.sameValue(sub[3], 4);
	const subCtor = new SubInt32([5, 6, 7]);
	assert.sameValue(subCtor instanceof SubInt32, true);
	assert.sameValue(subCtor.length, 3);
	assert.sameValue(subCtor[0], 5);
	assert.sameValue(subCtor[2], 7);
}

{
	const mapped = Int32Array.from([1, 2, 3], (x, i) => x * 10 + i);
	assert.sameValue(mapped[0], 10);
	assert.sameValue(mapped[1], 21);
	assert.sameValue(mapped[2], 32);
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "element access"
---*/

// The computed index i is 1 at every call.
function checkReads(a, i, first, second) {
	assert.sameValue(a[0], first);
	assert.sameValue(a[1], second);
	assert.sameValue(a[i], second);
	assert.sameValue(a[i + 1], undefined);
	assert.sameValue(a[i + 0.5], undefined);
}

// Each kind of element, and Float16Array for those that are read another way.
checkReads(new Int8Array([-5, 7]), 1, -5, 7);
checkReads(new Uint8Array([200, 3]), 1, 200, 3);
checkReads(new Uint8ClampedArray([255, 4]), 1, 255, 4);
checkReads(new Int16Array([-2, 9]), 1, -2, 9);
checkReads(new Uint16Array([65535, 9]), 1, 65535, 9);
checkReads(new Int32Array([-5, 7]), 1, -5, 7);
checkReads(new Uint32Array([2 ** 32 - 1, 7]), 1, 4294967295, 7);
checkReads(new Float32Array([1.5, -0.25]), 1, 1.5, -0.25);
checkReads(new Float64Array([1.5, -0.25]), 1, 1.5, -0.25);
checkReads(new Float16Array([1.5, -0.25]), 1, 1.5, -0.25);

// Views that start after the beginning of their buffer.
function viewWrite(T) {
	var base = new T(3), view = new T(base.buffer, T.BYTES_PER_ELEMENT, 1);
	view[0] = 5;
	view[1] = 6;
	return base;
}
for (const T of [Int32Array, Float64Array, Uint8Array]) {
	checkReads(new T(new T([1, 2, 3]).buffer, T.BYTES_PER_ELEMENT), 1, 2, 3);
	assert.compareArray(viewWrite(T), [0, 5, 0]);
}

// A view that tracks the length of its buffer, and a fixed-length one that the shrinking of its
// buffer leaves out of bounds although the bytes of its first element remain.
var tracking = new Int32Array(new ArrayBuffer(8, {maxByteLength: 16}));
tracking[0] = 1;
tracking[1] = 2;
var rab = new ArrayBuffer(12, {maxByteLength: 16}), fixed = new Int32Array(rab, 4, 2);
fixed[0] = 8;
fixed[1] = 9;
checkReads(tracking, 1, 1, 2);
checkReads(fixed, 1, 8, 9);
rab.resize(8);
fixed[0] = 3;
checkReads(fixed, 1, undefined, undefined);
rab.resize(12);
checkReads(fixed, 1, 8, 0);

// A detached buffer, and a typed array that has side data as the key of a WeakMap.
var detached = new Int32Array([1, 2]);
detached.buffer.transfer();
detached[0] = 5;
var key = new Float64Array([4, 5]);
new WeakMap().set(key, 1);
key[1] = 6;
checkReads(detached, 1, undefined, undefined);
checkReads(key, 1, 4, 6);

// The conversions of stored values.
function checkStores(a, values, expected) {
	for (let i = 0; i < values.length; i++) {
		a[1] = values[i];
		assert.sameValue(a[1], expected[i]);
	}
}
// The integers include some beyond 32 bits, and one beyond 64 bits.
checkStores(new Int8Array(2), [128, -129, 1.9, 2 ** 40 + 5], [-128, 127, 1, 5]);
checkStores(new Uint8Array(2), [256, -1, 1.9, 255], [0, 255, 1, 255]);
checkStores(new Uint8ClampedArray(2), [300, 1.5, -3, 2.5, 0.5, 254.5, 254.6, 0.7, NaN], [255, 2, 0, 2, 0, 254, 255, 1, 0]);
checkStores(new Int16Array(2), [32768, -32769], [-32768, 32767]);
checkStores(new Uint16Array(2), [65543, -1, 2 ** 53 + 2], [7, 65535, 2]);
checkStores(new Int32Array(2), [-1.5, 2 ** 31, -(2 ** 31) - 1, NaN, "6", 7.9], [-1, -2147483648, 2147483647, 0, 6, 7]);
checkStores(new Uint32Array(2), [2 ** 32 - 1, -1, 2 ** 32 + 3, 2 ** 64], [4294967295, 4294967295, 3, 0]);
checkStores(new Float32Array(2), [0.1, 2 ** 24 + 1, -0, 2 ** 128], [0.10000000149011612, 16777216, -0, Infinity]);
checkStores(new Float64Array(2), [0.1, -0, NaN], [0.1, -0, NaN]);

const f64 = new Float64Array(4);
const f32 = new Float32Array(4);
f64[0] = NaN;
f64[1] = Infinity;
f64[2] = -Infinity;
f64[3] = 1e100;
for (let i = 0; i < 4; i++) {
	f32[i] = f64[i];
}
assert.compareArray(f64, [NaN, Infinity, -Infinity, 1e100]);
assert.compareArray(f32, [NaN, Infinity, -Infinity, Infinity]);

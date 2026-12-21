// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "sort and toSorted order signed zeros, subnormals, infinities, NaNs and signed integers on both buffer types"
---*/

function check(view, expected) {
	const copy = view.toSorted();
	view.sort();
	assert.compareArray(view, expected);
	assert.compareArray(copy, expected);
}

for (const Buffer of [ArrayBuffer, SharedArrayBuffer]) {
	const bits32 = new Uint32Array(new Buffer(9 * 4));
	bits32.set([
		0x7fc00001, 0, 0x80000000, 0xff800000, 0x7f800000,
		0xffc00002, 1, 0x80000001, 0x3f800000,
	]);
	const tiny32 = 2 ** -149;
	check(new Float32Array(bits32.buffer),
		[-Infinity, -tiny32, -0, +0, tiny32, 1, Infinity, NaN, NaN]);

	// Exercise both sides of the counting sort threshold.
	for (const pad of [0, 5000]) {
		const bits16 = new Uint16Array(new Buffer((11 + pad) * 2));
		bits16.set([
			0x7e01, 0x7c00, 0, 0x8000, 0xfc00, 0xfe02,
			1, 0x8001, 0x3c00, 0xbc00, 0x7fff,
		]);
		bits16.fill(0x3c00, 11);
		const tiny16 = 2 ** -24;
		check(new Float16Array(bits16.buffer), [
			-Infinity, -1, -tiny16, -0, +0, tiny16,
			...Array(pad + 1).fill(1), Infinity, NaN, NaN, NaN,
		]);

		const ints = new Int16Array(new Buffer((5 + pad) * 2));
		ints.set([32767, -32768, 0, -1, 1]);
		check(ints, [-32768, -1, ...Array(pad + 1).fill(0), 1, 32767]);
	}
}

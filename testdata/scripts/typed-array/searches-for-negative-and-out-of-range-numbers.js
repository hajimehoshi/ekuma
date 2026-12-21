// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "searches for negative and out-of-range numbers"
flags: [noStrict]
---*/

function check(C, first, last, includes, large, negative, fraction, firstZero) {
	var a = new C([5, -1, 255, 65535, -129, 0.5, 7, -1, 0]);
	assert.sameValue(a.indexOf(-1), first);
	assert.sameValue(a.lastIndexOf(-1), last);
	assert.sameValue(a.includes(255), includes);
	assert.sameValue(a.indexOf(65535), large);
	assert.sameValue(a.indexOf(-129), negative);
	assert.sameValue(a.indexOf(0.5), fraction);
	assert.sameValue(a.lastIndexOf(0), 8);
	assert.sameValue(a.indexOf(-0), firstZero);
}
check(Int8Array, 1, 7, false, -1, -1, -1, 5);
check(Int16Array, 1, 7, true, -1, 4, -1, 5);
check(Int32Array, 1, 7, true, 3, 4, -1, 5);
check(Uint8Array, -1, -1, true, -1, -1, -1, 5);
check(Uint16Array, -1, -1, true, 1, -1, -1, 5);
check(Uint8ClampedArray, -1, -1, true, -1, -1, -1, 1);
check(Float32Array, 1, 7, true, 3, 4, 5, 8);

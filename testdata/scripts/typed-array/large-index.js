// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "large index"
flags: [noStrict]
---*/

// An index whose byte offset does not fit in 32 bits is out of bounds.
var a = new Float64Array([1.5]);
for (var i of [2 ** 29, 2 ** 31, 2 ** 32 - 2]) {
	a[i] = 2;
	assert.sameValue(a[i], undefined);
	assert.sameValue(a[0], 1.5);
}

const shared = new Uint8Array(new SharedArrayBuffer(16));
shared[0] = 42;
assert.sameValue(shared[0x80000000], undefined);
shared[0x80000000] = 99;
assert.sameValue(shared[0], 42);
assert.sameValue(shared[0x80000000], undefined);

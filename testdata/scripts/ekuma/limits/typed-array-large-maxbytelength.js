// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "large maxByteLength"
flags: [noStrict]
---*/

// A maxByteLength above 2^31 either keeps the buffer resizable or, where an int
// cannot hold it, is a RangeError.
for (var f of [() => new ArrayBuffer(0, {maxByteLength: 2 ** 32 - 1}), () => new SharedArrayBuffer(0, {maxByteLength: 2 ** 32 - 1})]) {
	let buffer;
	try {
		buffer = f();
	} catch (e) {
		assert.sameValue(e instanceof RangeError, true);
		continue;
	}
	assert.sameValue(buffer.resizable ?? buffer.growable, true);
	assert.sameValue(buffer.maxByteLength, 2 ** 32 - 1);
}

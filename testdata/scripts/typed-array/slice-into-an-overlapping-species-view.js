// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "slice into a view of the same buffer at a later offset copies byte by byte in ascending order, also past 64 KiB"
---*/

const count = 65536 + 17;
const shift = 3;
const buffer = new ArrayBuffer(count + shift);
const view = new Uint8Array(buffer, 0, count);
view.set([1, 2, 3]);
view.constructor = {
	[Symbol.species]: function(length) {
		return new Uint8Array(buffer, shift, length);
	},
};
const out = view.slice(0, count);
let mismatch = -1;
for (let i = 0; i < count && mismatch < 0; i++) {
	if (out[i] !== i % shift + 1) mismatch = i;
}
assert.sameValue(mismatch, -1, "the first index with another value");

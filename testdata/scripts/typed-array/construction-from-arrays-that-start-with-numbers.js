// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "construction from arrays that start with numbers"
flags: [noStrict]
---*/

var v = {valueOf() { return -1; }};
assert.compareArray(new Int8Array([1, 300, "7", v, 2.9]), [1, 44, 7, -1, 2]);
assert.compareArray(Int16Array.from([1, 70000, "7", v]), [1, 4464, 7, -1]);
assert.compareArray(Float32Array.from([1, 2], x => x * 2), [2, 4]);
assert.compareArray(new Uint8Array([1, , 3]), [1, 0, 3]);
assert.compareArray(Uint8Array.from({length: 2, 0: 9}), [9, 0]);

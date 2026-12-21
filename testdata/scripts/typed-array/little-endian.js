// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "little-endian"
flags: [noStrict]
---*/

// The specification leaves the byte order of typed arrays to the platform.
assert.compareArray(new Uint8Array(new Uint16Array([0x0102]).buffer), [2, 1]);
assert.compareArray(new Uint8Array(new Int32Array([-2]).buffer), [254, 255, 255, 255]);
assert.compareArray(new Uint8Array(new Float32Array([1.5]).buffer), [0, 0, 192, 63]);
assert.compareArray(new Uint8Array(new Float64Array([-2]).buffer), [0, 0, 0, 0, 0, 0, 0, 192]);
assert.compareArray(new Uint8Array(new Float16Array([1.5]).buffer), [0, 62]);
assert.compareArray(new Uint8Array(new BigInt64Array([-0x0102n]).buffer), [254, 254, 255, 255, 255, 255, 255, 255]);

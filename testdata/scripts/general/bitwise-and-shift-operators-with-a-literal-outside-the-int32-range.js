// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "bitwise and shift operators with a literal outside the int32 range"
flags: [noStrict]
---*/

var h = -123456789, v = 5, w = 7;
w |= 0x80000000;
assert.sameValue(h & 0xFFFFFFFF, -123456789);
assert.sameValue(h | 0x80000000, -123456789);
assert.sameValue(h << 1e21, -123456789);
assert.sameValue(h >> 33, -61728395);
assert.sameValue(h >>> 32, 4171510507);
assert.sameValue(v | 1e21, -559939579);
assert.sameValue(v & 1e21, 0);
assert.sameValue(0 | 4294967301, 5);
assert.sameValue(v | 1e400, 5);
assert.sameValue(w, -2147483641);

var sum = 0;
for (var i = 0; i < 20; i++) sum += ~i;
assert.sameValue(sum, -210);

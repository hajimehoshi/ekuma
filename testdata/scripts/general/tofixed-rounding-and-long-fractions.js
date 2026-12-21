// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "toFixed rounding and long fractions"
flags: [noStrict]
---*/

assert.sameValue((2.5).toFixed(0), "3");
assert.sameValue((-1.375).toFixed(2), "-1.38");
assert.sameValue((255.0625).toFixed(3), "255.063");
assert.sameValue((9.99).toFixed(1), "10.0");
assert.sameValue((-0.0001).toFixed(2), "-0.00");
assert.sameValue((0.001).toFixed(5), "0.00100");
assert.sameValue((123456789012.1).toFixed(15), "123456789012.100006103515625");
assert.sameValue((12345678.1).toFixed(19), "12345678.0999999996274709702");
assert.sameValue((2 ** 63 + 2 ** 11).toFixed(2), "9223372036854777856.00");

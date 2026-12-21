// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "toPrecision rounding of integer and fraction digits"
flags: [noStrict]
---*/

assert.sameValue((125).toPrecision(2), "1.3e+2");
assert.sameValue((12.5).toPrecision(2), "13");
assert.sameValue((12.25).toPrecision(3), "12.3");
assert.sameValue((0.125).toPrecision(2), "0.13");
assert.sameValue((2 ** 64 - 2 ** 11).toPrecision(18), "1.84467440737095496e+19");
assert.sameValue((0.000123).toPrecision(2), "0.00012");
assert.sameValue((0.1171875).toPrecision(3), "0.117");
assert.sameValue((0.0999).toPrecision(2), "0.10");
assert.sameValue((2 ** -23).toPrecision(3), "1.19e-7");
assert.sameValue((2 ** -17).toPrecision(3), "0.00000763");
assert.sameValue((123456).toPrecision(2), "1.2e+5");
assert.sameValue((12).toPrecision(2), "12");

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "toPrecision fixed rounding and exponent carry"
flags: [noStrict]
---*/

assert.sameValue((1.25).toPrecision(2), "1.3");
assert.sameValue((-9.95).toPrecision(2), "-9.9");
assert.sameValue((-9.999).toPrecision(3), "-10.0");
assert.sameValue((99.5).toPrecision(2), "1.0e+2");
assert.sameValue((0.0000009999999).toPrecision(2), "0.0000010");

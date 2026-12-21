// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Math functions near the ends of the double range"
flags: [noStrict]
---*/

assert.sameValue(Math.cosh(710), 1.1169973830808557e+308);
assert.sameValue(Math.sinh(-710), -1.1169973830808557e+308);
assert.sameValue(Math.cosh(711), Infinity);
assert.sameValue(Math.expm1(709.782712893384), 1.7976931348622732e+308);
assert.sameValue(Math.exp(-745), 5e-324);
assert.sameValue(Math.cosh(709.5), 6.774931596573164e+307);
assert.sameValue(Math.sinh(-709.5), -6.774931596573164e+307);

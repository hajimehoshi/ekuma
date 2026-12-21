// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "exact ties finer than one ulp"
flags: [noStrict]
---*/

assert.sameValue((2 ** -24).toExponential(15), "5.960464477539063e-8");
assert.sameValue((0.45).toFixed(53), "0.45000000000000001110223024625156540423631668090820313");
assert.sameValue((2 ** -24).toPrecision(16), "5.960464477539063e-8");
assert.sameValue((-9.5).toExponential(0), "-1e+1");
assert.sameValue((99.5).toFixed(0), "100");

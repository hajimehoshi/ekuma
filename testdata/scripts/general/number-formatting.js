// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "number formatting"
flags: [noStrict]
---*/

assert.sameValue(String(0.1 + 0.2), "0.30000000000000004");
assert.sameValue(String(1e21), "1e+21");
assert.sameValue(String(1e-7), "1e-7");
assert.sameValue(String(-0), "0");
assert.sameValue(String(123456789012345680000), "123456789012345680000");
assert.sameValue((255).toString(16), "ff");
assert.sameValue((1.005).toFixed(2), "1.00");
assert.sameValue(String(5e-324), "5e-324");

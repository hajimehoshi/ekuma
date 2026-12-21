// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "BigInt exponentiation by a huge exponent"
flags: [noStrict]
---*/

assert.sameValue(0n ** (2n ** 64n), 0n);
assert.sameValue(1n ** (2n ** 64n), 1n);
assert.sameValue((-1n) ** (2n ** 64n + 1n), -1n);
assert.throws(RangeError, () => (2n ** 256n) ** (2n ** 24n));

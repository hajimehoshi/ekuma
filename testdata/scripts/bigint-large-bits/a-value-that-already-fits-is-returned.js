// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a value that already fits is returned"
flags: [noStrict]
---*/

assert.sameValue(BigInt.asIntN(2 ** 53 - 1, -5n), -5n);
assert.sameValue(BigInt.asUintN(2 ** 53 - 1, 5n), 5n);

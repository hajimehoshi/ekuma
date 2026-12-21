// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array and list formatting reject output beyond the string size limit"
---*/

const sparse = [];
sparse.length = 2 ** 32 - 1;
assert.throws(RangeError, () => sparse.toLocaleString());
const item = "x".repeat(1 << 20);
assert.throws(RangeError, () => new Intl.ListFormat("en").format(Array(1100).fill(item)));

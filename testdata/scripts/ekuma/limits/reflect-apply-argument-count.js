// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Reflect.apply throws a RangeError for an argument list of more than 2**24 elements"
---*/

assert.throws(RangeError, () => Reflect.apply(() => {}, null, new Array((1 << 24) + 1)));

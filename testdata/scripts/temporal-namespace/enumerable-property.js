// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "enumerable property"
flags: [noStrict]
---*/

Temporal.x = 1;
assert.compareArray(Object.keys(Temporal), ["x"]);
assert.sameValue(Object.getOwnPropertyNames(Temporal).indexOf("x"), 9);

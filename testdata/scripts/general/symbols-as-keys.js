// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "symbols as keys"
flags: [noStrict]
---*/

var s = Symbol("k"), o = { [s]: 1, x: 2 };
assert.sameValue(o[s], 1);
assert.sameValue(Object.keys(o).length, 1);
assert.sameValue(typeof s, "symbol");
assert.sameValue(s.toString(), "Symbol(k)");
assert.sameValue(Object.getOwnPropertySymbols(o).length, 1);

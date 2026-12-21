// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Symbol.metadata"
flags: [noStrict]
---*/

var d = Object.getOwnPropertyDescriptor(Symbol, "metadata");
var f = Object.getOwnPropertyDescriptor(Function.prototype, Symbol.metadata);
assert.sameValue(typeof Symbol.metadata, "symbol");
assert.sameValue(Symbol.metadata.description, "Symbol.metadata");
assert.sameValue(d.writable, false);
assert.sameValue(d.enumerable, false);
assert.sameValue(d.configurable, false);
assert.sameValue(f.value, null);
assert.sameValue(f.writable, false);
assert.sameValue(f.enumerable, false);
assert.sameValue(f.configurable, false);
assert.sameValue((function () {})[Symbol.metadata], null);

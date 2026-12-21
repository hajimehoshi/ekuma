// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Object.prototype.toString of primitives"
flags: [noStrict]
---*/

var ts = Object.prototype.toString;
Object.defineProperty(String.prototype, Symbol.toStringTag, { value: "Str" });
assert.sameValue(ts.call(1), "[object Number]");
assert.sameValue(ts.call("s"), "[object Str]");
assert.sameValue(ts.call(true), "[object Boolean]");
assert.sameValue(ts.call(Symbol()), "[object Symbol]");
assert.sameValue(ts.call(1n), "[object BigInt]");

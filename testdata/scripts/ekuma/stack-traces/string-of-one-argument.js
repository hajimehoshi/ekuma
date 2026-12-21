// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "String called with one argument of each kind"
---*/

assert.sameValue(String(12), "12");
assert.sameValue(String(-0), "0");
assert.sameValue(String(1.5), "1.5");
assert.sameValue(String(1e21), "1e+21");
assert.sameValue(String(-1e-7), "-1e-7");
assert.sameValue(String(NaN), "NaN");
var s = "a string longer than eight bytes";
assert.sameValue(String(s), s);
assert.sameValue(String(true), "true");
assert.sameValue(String(null), "null");
assert.sameValue(String(undefined), "undefined");
assert.sameValue(String(10n), "10");
assert.sameValue(String(Symbol("a")), "Symbol(a)");
assert.sameValue(String({ toString() { return "object"; } }), "object");
assert.sameValue(typeof new String(5), "object");

// A conversion that runs code runs inside String.
var line;
try {
  String({ toString() { throw new Error("m"); } });
} catch (e) {
  line = e.stack.split("\n")[2];
}
assert.sameValue(line, "    at String (<anonymous>)");

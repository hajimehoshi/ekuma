// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "compiling a RegExp from a literal leaves the other objects of the literal alone"
flags: [noStrict]
---*/

function f() { return /a/g; }
var r1 = f(), r2 = f();
r1.compile("b", "i");
assert.sameValue(r1 !== r2, true);
assert.sameValue(r1.source, "b");
assert.sameValue(r1.flags, "i");
assert.sameValue(r2.source, "a");
assert.sameValue(r2.flags, "g");
assert.sameValue(r2.test("A"), false);
assert.sameValue(f().test("a"), true);

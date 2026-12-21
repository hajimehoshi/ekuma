// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "inheritance"
flags: [noStrict]
---*/

function meta(key, value) { return (v, c) => { c.metadata[key] = value; }; }
function append(value) { return (v, c) => { c.metadata.list = [...(c.metadata.list ?? []), value]; }; }
@meta("a", "x") @append("x")
class A { @meta("b", "y") m() {} }
class B extends A {}
@append("z")
class C extends B { @meta("b", "z") m() {} }
var am = A[Symbol.metadata], cm = C[Symbol.metadata];
assert.sameValue(Object.getPrototypeOf(cm) === am, true);
assert.sameValue(B[Symbol.metadata] === am, true);
assert.sameValue(Object.hasOwn(B, Symbol.metadata), false);
assert.sameValue(cm.a, "x");
assert.sameValue(cm.b, "z");
assert.sameValue(am.b, "y");
assert.compareArray(cm.list, ["x", "z"]);
assert.compareArray(am.list, ["x"]);

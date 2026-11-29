// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Function.prototype.toString returns valid NativeFunction syntax for native accessors"
---*/

const sBadSpace = Symbol("a b");
const sBadSyntax = Symbol("](){}");
const sComma = Symbol("a, b");
const sInjection = Symbol("a](){}, b");
const sValid = Symbol("ok");

class C {
	accessor ["set foo"] = 1;
	accessor ["[bad syntax"] = 2;
	accessor [sBadSpace] = 3;
	accessor [sBadSyntax] = 4;
	accessor [sComma] = 5;
	accessor [sInjection] = 6;
	accessor [sValid] = 7;
	accessor bar = 8;
}

const fallback = "function () { [native code] }";
for (const key of ["set foo", "[bad syntax", sBadSpace, sBadSyntax, sComma, sInjection]) {
	const d = Object.getOwnPropertyDescriptor(C.prototype, key);
	assert.sameValue(d.get.toString(), fallback);
	assert.sameValue(d.set.toString(), fallback);
}

const dValid = Object.getOwnPropertyDescriptor(C.prototype, sValid);
assert.sameValue(dValid.get.toString(), "function get [ok]() { [native code] }");
assert.sameValue(dValid.set.toString(), "function set [ok]() { [native code] }");

const dBar = Object.getOwnPropertyDescriptor(C.prototype, "bar");
assert.sameValue(dBar.get.toString(), "function get bar() { [native code] }");
assert.sameValue(dBar.set.toString(), "function set bar() { [native code] }");

assert.sameValue(Array.prototype[Symbol.iterator].toString(), "function values() { [native code] }");
assert.sameValue(String.prototype[Symbol.iterator].toString(), "function [Symbol.iterator]() { [native code] }");

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "undecorated class"
flags: [noStrict]
---*/

// A class gets the property only when hasDecorators is true.
@(() => {}) class A {}
class B { accessor x; static {} }
class C extends A { accessor x; }
assert.sameValue(Object.hasOwn(B, Symbol.metadata), false);
assert.sameValue(B[Symbol.metadata], null);
assert.sameValue(Object.hasOwn(C, Symbol.metadata), false);
assert.sameValue(C[Symbol.metadata] === A[Symbol.metadata], true);

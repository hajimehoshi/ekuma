// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "the heritage and computed keys of a class are strict"
flags: [noStrict]
---*/

assert.throws(TypeError, () => { class B extends (Object.freeze({}).x = 1, Object) {} });
assert.throws(TypeError, () => { class C { [(Object.freeze({}).y = 1, "m")]() {} } });

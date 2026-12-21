// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "getter of caller"
flags: [noStrict]
---*/

function f() {}
function g() {}
var get = Object.getOwnPropertyDescriptor(f, "caller").get;
assert.sameValue(typeof get, "function");
assert.sameValue(get, Object.getOwnPropertyDescriptor(g, "caller").get);
assert.throws(TypeError, () => get.call(function() { "use strict"; }));

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "caller of a sloppy function"
flags: [noStrict]
---*/

function f() { return f.caller; }
function g() { return f(); }
var a = () => f();
var o = { m() { return f(); } };
assert.sameValue(f.caller === null, true);
assert.sameValue(f() === null, true);
assert.sameValue(g() === g, true);
assert.sameValue(a() === a, true);
assert.sameValue(o.m() === o.m, true);
assert.sameValue(f.caller === null, true);

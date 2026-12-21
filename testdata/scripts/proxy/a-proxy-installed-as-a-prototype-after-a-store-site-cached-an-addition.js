// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a proxy installed as a prototype after a store site cached an addition"
flags: [noStrict]
---*/

var calls = 0;
function g(o) { o.y = 1; }
var proto = {};
g(Object.create(proto));
Object.setPrototypeOf(proto, new Proxy({}, { set(t, k, v, r) { calls++; assert.sameValue(k, "y"); return true; } }));
var o = Object.create(proto);
g(o);
assert.sameValue(calls, 1);
assert.sameValue(Object.hasOwn(o, "y"), false);

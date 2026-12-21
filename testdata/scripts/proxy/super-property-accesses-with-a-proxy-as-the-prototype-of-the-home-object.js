// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "super property accesses with a proxy as the prototype of the home object"
flags: [noStrict]
---*/

var log = [];
var proto = new Proxy({}, {
	get(t, k, r) { assert.sameValue(r, obj); log.push("get", k); return 1; },
	set(t, k, v, r) { assert.sameValue(r, obj); log.push("set", k); return true; },
});
var obj = { __proto__: proto, m() { super.y = 2; return super.x; } };
assert.sameValue(obj.m(), 1);
assert.compareArray(log, ["set", "y", "get", "x"]);

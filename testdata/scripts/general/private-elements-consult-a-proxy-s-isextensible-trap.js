// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "private elements consult a proxy's isExtensible trap"
flags: [noStrict]
---*/

var log = [];
function trap(name) { return { isExtensible(t) { log.push(name); return Reflect.isExtensible(t); } }; }
class C extends function (o) { return o; } {
	#a() {} get #b() { return 1; } set #b(v) {} #f = log.push("f"); #g = 1;
	static has(o) { return #a in o && #b in o && #f in o && #g in o; } }
var p = new Proxy({}, trap("x"));
new C(p);
assert.compareArray(log, ["x", "x", "f", "x", "x"]);
assert.sameValue(C.has(p), true);
log = [];
var q = new Proxy(Object.preventExtensions({}), trap("y"));
var error;
try { new C(q); } catch (e) { error = e; }
assert.sameValue(error instanceof TypeError, true);
assert.compareArray(log, ["y"]);
assert.sameValue(C.has(q), false);

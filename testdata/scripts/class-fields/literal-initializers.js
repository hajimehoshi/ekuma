// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "literal field initializers give their values, and undefined follows its binding"
flags: [noStrict]
---*/

class C {
	n = 1.5;
	s = "s";
	t = true;
	z = null;
	u = undefined;
	static k = "static";
	[Symbol.iterator] = 0;
}
var c = new C();
assert.sameValue(c.n, 1.5);
assert.sameValue(c.s, "s");
assert.sameValue(c.t, true);
assert.sameValue(c.z, null);
assert.sameValue(c.u, undefined);
assert.sameValue(C.k, "static");
assert.sameValue(c[Symbol.iterator], 0);
assert.sameValue("u" in c, true);

assert.sameValue((function() {
	var undefined = 5;
	class D {
		u = undefined;
	}
	return new D().u;
})(), 5);

var E = class undefined {
	u = undefined;
};
assert.sameValue(new E().u, E);

assert.sameValue((function() {
	eval("var undefined = 6");
	class F {
		u = undefined;
	}
	return new F().u;
})(), 6);

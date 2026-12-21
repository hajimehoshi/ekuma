// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "decorated methods and accessors"
flags: [noStrict]
---*/

function twice(v) { return function () { return v.call(this) * 2; }; }
class S {
	@twice m() { return 1; }
	@twice get g() { return 2; }
	@twice static #sm() { return 3; }
	@((v) => ({ get() { return v.get.call(this) * 2; }, set(x) { v.set.call(this, x + 1); } })) accessor a = 3;
	@((v) => ({ init: x => x + 100 })) @((v) => ({ init: x => x * 2 })) accessor #b = 1;
	@((v) => x => x + 1) @((v) => x => x * 3) f = 2;
	b() { return this.#b; }
	static sm() { return S.#sm(); }
}
var s = new S(), a = s.a;
s.a = 5;
assert.sameValue(s.m(), 2);
assert.sameValue(s.g, 4);
assert.sameValue(S.sm(), 6);
assert.sameValue(a, 6);
assert.sameValue(s.a, 12);
assert.sameValue(s.b(), 202);
assert.sameValue(s.f, 9);

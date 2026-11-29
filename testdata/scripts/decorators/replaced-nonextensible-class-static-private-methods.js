// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "finishClass checks [[IsExtensible]] before adding static private methods or accessors to a decorated class"
---*/

class R { static [Symbol.metadata] = null; }
Object.preventExtensions(R);

let err = "";
try {
	@(() => R)
	class C {
		static #m() { return 42; }
		static get #g() { return 77; }
	}
} catch (e) {
	err = e.name;
}
assert.sameValue(err, "TypeError");

// Proxy isExtensible trap is invoked when adding static private methods.
let trapped = false;
class R2 { static [Symbol.metadata] = null; }
const P = new Proxy(R2, {
	isExtensible(t) {
		trapped = true;
		return Reflect.isExtensible(t);
	},
});
@(() => P)
class D {
	static #m() { return 1; }
}
assert.sameValue(trapped, true);

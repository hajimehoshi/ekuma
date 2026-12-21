// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "many top-level declarations and private names"
flags: [noStrict]
---*/

var v0, v1, v2, v3, v4, v5, v6, v7, v8, v9;var v0, v1, v2, v3, v4, v5, v6, v7, v8, v9;var w0, w1, w2, w3, w4, w5, w6, w7, w8, w9;
let lexA = 1; class K {} { function annexF() {} }
assert.sameValue(lexA, 1);
assert.sameValue("lexA" in globalThis, false);
assert.sameValue(typeof K, "function");
assert.sameValue(typeof annexF, "function");
(function () {
	"use strict";
	w0 = String(1);
	assert.throws(ReferenceError, () => { undeclaredU = String(1); });
})();
var names = Array.from({length: 20}, (_, i) => "#p" + i + " = " + i + ";").join("");
assert.sameValue(eval("new (class { " + names + " get #q() { return 1; } set #q(v) {} m() { return this.#p19 + this.#q; } })().m()"), 20);
assert.throws(SyntaxError, () => eval("(class { " + names + " #p3; })"));

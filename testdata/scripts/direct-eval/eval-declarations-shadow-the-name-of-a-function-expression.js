// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "eval declarations shadow the name of a function expression"
flags: [noStrict]
---*/

(function f() {
	assert.sameValue(typeof f, "function");
	eval("var f = 1");
	assert.sameValue(typeof f, "number");
})();
assert.sameValue((function f() { eval("function f() { return 1; }"); return f(); })(), 1);
assert.sameValue((function f() { eval("var f"); f = 2; return f; })(), 2);

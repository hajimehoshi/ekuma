// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "eval declarations in parameter defaults shadow the name of a function expression"
flags: [noStrict]
---*/

(function f(x = eval("var f = 3"), y = () => f) {
	assert.sameValue(typeof f, "number");
	assert.sameValue(y(), 3);
})();
assert.sameValue((function f(x = () => f, y = eval("var f = 4")) { return x(); })(), 4);
assert.sameValue((function f(x = eval("1"), y = () => typeof f) { return y(); })(), "function");

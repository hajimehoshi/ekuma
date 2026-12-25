// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a function declared in a block is hoisted over a variable of an outer function, whose value another function reads in a loop"
flags: [noStrict]
---*/

assert.sameValue((function() {
	var f = 1;
	return (function() {
		let out = 0;
		for (let i = 0; i < 2; i++) {
			out += typeof f === "number" ? f : 10;
		}
		return out;
	})() + (function() {
		if (true) { function f() {} }
		return typeof f;
	})();
})(), "2function");

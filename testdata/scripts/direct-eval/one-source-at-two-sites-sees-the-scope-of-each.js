// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "one source at two sites sees the scope of each"
flags: [noStrict]
---*/

var src = "var v = typeof x == 'undefined' ? 'none' : x; v";
function f(x) {
	assert.sameValue(eval(src), "param");
	{
		let x = "block";
		assert.sameValue(eval(src), "block");
	}
	assert.sameValue(v, "block");
}
f("param");

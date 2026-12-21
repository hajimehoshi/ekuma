// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "A function nested in another reads the arguments of the outer one through a variable declared with their value"
---*/

function outer() {
	var a = arguments;
	function inner() {
		return a[0];
	}
	assert.sameValue(a.length, 2);
	assert.sameValue(inner(), 1);
}
outer(1, 2);

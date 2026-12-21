// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "A class declaration in a block shadows a variable of its name declared with the value of arguments"
---*/

function f() {
	var a = arguments;
	{
		class a {}
		assert.sameValue(a.length, 0);
		assert.sameValue(a[0], undefined);
	}
}
f(1, 2);

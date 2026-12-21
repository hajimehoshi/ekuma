// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "arguments filled from the end keep their mapping"
flags: [noStrict]
---*/

function f(a, b) {
	for (var i = 99; i >= 2; i--) arguments[i] = i;
	a = "a"; arguments[1] = "b";
	assert.sameValue(arguments[0], "a");
	assert.sameValue(b, "b");
	assert.sameValue(arguments.length, 2);
	assert.sameValue(arguments[50], 50);
}
f(1, 2);

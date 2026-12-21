// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "A use of a variable declared with the value of arguments other than a read of its length or elements sees the arguments object"
---*/

function pass() {
	var a = arguments;
	assert.sameValue(a.length, 1);
	assert.sameValue(Object.prototype.toString.call(a), "[object Arguments]");
}
pass(1);

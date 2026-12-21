// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "spread calls of eval and of another function named eval, in and out of tail position"
flags: [noStrict]
---*/

var x = "global";
function direct() {
	var x = "local";
	return eval(...["x"]);
}
function directInTailPosition() {
	"use strict";
	var x = "strict local";
	return eval(...["x"]);
}
function other() {
	var eval = function (...args) {
		return args;
	};
	var inTailPosition = function () {
		"use strict";
		return eval(...[3, 4]);
	};
	assert.compareArray(eval(...[1, 2]), [1, 2]);
	assert.compareArray(inTailPosition(), [3, 4]);
}
assert.sameValue(direct(), "local");
assert.sameValue(directInTailPosition(), "strict local");
other();

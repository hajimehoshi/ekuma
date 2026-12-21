// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "arguments objects keep their elements when they grow past the arguments of the call"
---*/

function grow() {
	Array.prototype.push.call(arguments, "x", "y");
	arguments[0] = "z";
	return arguments;
}
assert.compareArray(grow(), ["z", "y"]);
assert.compareArray(grow(1), ["z", "x", "y"]);
assert.compareArray(grow(1, 2, 3, 4), ["z", 2, 3, 4, "x", "y"]);
assert.compareArray(grow(1, 2, 3, 4, 5), ["z", 2, 3, 4, 5, "x", "y"]);

function keep(a, b) {
	"use strict";
	var args = arguments;
	return function () {
		return args;
	};
}
var k1 = keep(1, 2, 3), k2 = keep(4);
assert.compareArray(k1(), [1, 2, 3]);
assert.compareArray(k2(), [4]);

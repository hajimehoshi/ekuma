// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "lengths of objects read at a warm site"
---*/

// The length read at one site of arguments objects, of objects with an own length in
// different slots, of a function, and of an object that inherits it, whose prototype then
// changes the value and makes it a getter.
function len(x) {
	return x.length;
}
function args() {
	return len(arguments);
}
function strictArgs() {
	"use strict";
	return len(arguments);
}
function Proto() {}
Proto.prototype.length = 5;
var inherits = new Proto();
for (var k = 0; k < 3; k++) {
	assert.sameValue(args(), 0);
	assert.sameValue(args(1, 2), 2);
	assert.sameValue(strictArgs(1, 2, 3), 3);
	assert.sameValue(len({length: 4}), 4);
	assert.sameValue(len({a: 1, length: 6}), 6);
	assert.sameValue(len(function (a, b) {}), 2);
	assert.sameValue(len(inherits), 5);
}
Proto.prototype.length = 7;
assert.sameValue(len(inherits), 7);
Object.defineProperty(Proto.prototype, "length", {get() { return 8; }});
assert.sameValue(len(inherits), 8);

assert.sameValue(len(Object.create(String.prototype)), 0);
assert.sameValue(len("é"), 1);

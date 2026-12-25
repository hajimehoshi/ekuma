// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a strict tail call through apply keeps the variables that the callee reads, and a constructor that returns the number of a call returns this"
flags: [onlyStrict]
---*/

function readsCaptured(x) {
	let captured = x * 2;
	function readCaptured(add) { return captured + add; }
	return readCaptured.apply(null, { length: 1, get 0() { return 5; } });
}
assert.sameValue(readsCaptured(20), 45);

function Constructor() {
	this.ok = true;
	return Math.max(1, 2);
}
assert.sameValue(new Constructor().ok, true);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "apply(null, arguments) forwards 20000 arguments to functions with and without surplus arguments"
flags: [onlyStrict]
---*/

function add(a, b) {
	return a + b;
}
function last(a) {
	return a + arguments.length + arguments[arguments.length - 1];
}
function forwardToAdd() {
	return add.apply(null, arguments);
}
function forwardToLast() {
	return last.apply(null, arguments);
}
const args = Array.from({ length: 20000 }, (_, i) => i);
assert.sameValue(forwardToAdd.apply(null, args), 1);
assert.sameValue(forwardToLast.apply(null, args), 20000 + 19999);

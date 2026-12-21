// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "arguments of a sloppy function"
flags: [noStrict]
---*/

// The arguments beyond the parameters outlive the registers they arrived in.
function f(a) {
	a = 3;
	var args = f.arguments;
	var first = args[0];
	args[0] = 9;
	assert.sameValue(args.length, 2);
	assert.sameValue(first, 3);
	assert.sameValue(args[1], 2);
	assert.sameValue(a, 3);
	assert.sameValue(args.callee === f, true);
	assert.sameValue(args === f.arguments, false);
}
function r(n) {
	if (n) r(n - 1);
	assert.sameValue(r.arguments[0], n);
}
assert.sameValue(f.arguments, null);
f(1, 2);
r(2);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "A getter on a prototype that a read of arguments reaches receives the arguments object, which later reads use"
---*/

Object.defineProperty(Object.prototype, "5", {
	get() {
		return this;
	},
	configurable: true,
});

function expose(a) {
	const args = arguments[5];
	args[0] = 9;
	args.length = 3;
	assert.sameValue(args === arguments[5], true);
	assert.sameValue(arguments[0], 9);
	assert.sameValue(arguments.length, 3);
}
expose(1);

delete Object.prototype[5];

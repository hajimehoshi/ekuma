// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Reentrant exhaustion during exec preserves the outer empty match and advances lastIndex"
---*/

let iter;
let calls = 0;
const matcher = {
	lastIndex: 0,
	exec() {
		if (++calls !== 1) return null;
		const inner = iter.next();
		assert.sameValue(inner.done, true);
		assert.sameValue(inner.value, undefined);
		return [""];
	},
};
const rx = {
	flags: "g",
	[Symbol.species]: function() { return matcher; },
};
rx.constructor = rx;
iter = RegExp.prototype[Symbol.matchAll].call(rx, "abc");
const first = iter.next();
const second = iter.next();
assert.sameValue(first.done, false);
assert.sameValue(Array.isArray(first.value), true);
assert.compareArray(first.value, [""]);
assert.sameValue(matcher.lastIndex, 1);
assert.sameValue(second.done, true);
assert.sameValue(second.value, undefined);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "postfix updates of local variables convert once"
flags: [noStrict]
---*/

(function () {
	let calls = 0;
	let x = { valueOf() { calls++; return 5; } };
	const oldX = x++;
	let y = 1n;
	const oldY = y--;
	assert.sameValue(oldX, 5);
	assert.sameValue(x, 6);
	assert.sameValue(calls, 1);
	assert.sameValue(typeof oldY, "bigint");
	assert.sameValue(oldY, 1n);
	assert.sameValue(y, 0n);
})();

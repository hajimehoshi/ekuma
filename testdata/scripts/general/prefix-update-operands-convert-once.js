// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "prefix update operands convert once"
flags: [noStrict]
---*/

(function () {
	let calls = 0;
	let i = { valueOf() { calls++; return "1"; } };
	let j = 3n;
	const a = [10, 20, 30];
	assert.sameValue(a[++i], 30);
	assert.sameValue(a[--j], 30);
	assert.sameValue(i, 2);
	assert.sameValue(j, 2n);
	assert.sameValue(calls, 1);
})();

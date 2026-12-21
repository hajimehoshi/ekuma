// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "prefix update result survives a setter"
flags: [noStrict]
---*/

(function () {
	let i = 1;
	const o = { set x(v) { i = 9; } };
	assert.sameValue(o.x = ++i, 2);
	assert.sameValue(i, 9);
})();

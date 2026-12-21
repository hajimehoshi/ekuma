// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "prefix update result survives destructuring"
flags: [noStrict]
---*/

(function () {
	let i = 0, j;
	const result = ({ constructor: i, toFixed: j } = ++i);
	assert.sameValue(result, 1);
	assert.sameValue(j === Number.prototype.toFixed, true);
})();

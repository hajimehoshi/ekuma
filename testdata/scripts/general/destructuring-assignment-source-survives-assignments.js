// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "destructuring assignment source survives assignments"
flags: [noStrict]
---*/

(function () {
	let i = 0, j;
	const result = ({ constructor: i, toFixed: j } = i);
	assert.sameValue(result, 0, "the pattern assigns the source");
	assert.sameValue(j === Number.prototype.toFixed, true, "the pattern assigns the source");
})();

(function () {
	let i = { get a() { i = null; return 1; }, b: 2 }, a, b;
	const result = ({ a, b } = i);
	assert.sameValue(typeof result, "object", "a getter assigns the source");
	assert.sameValue(a, 1, "a getter assigns the source");
	assert.sameValue(b, 2, "a getter assigns the source");
})();

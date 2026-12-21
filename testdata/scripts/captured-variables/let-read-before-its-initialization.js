// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "let read before its initialization"
flags: [noStrict]
---*/

function f() {
	const g = () => x;
	function h() { return x; }
	assert.throws(ReferenceError, g);
	assert.throws(ReferenceError, h);
	let x = 1;
	assert.sameValue(g(), 1);
	assert.sameValue(h(), 1);
}
f();

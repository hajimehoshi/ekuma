// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "with scope outside a block binding"
flags: [noStrict]
---*/

var o = {x: 1, y: 2, this: 3};
with (o) {
	let x = 5;
	{
		let y = 6;
		assert.sameValue(x, 5);
		assert.sameValue(y, 6);
		assert.sameValue(this, globalThis);
	}
}

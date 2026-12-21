// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "one source at one site sees the current values"
flags: [noStrict]
---*/

function f(x, expected) {
	for (let i = 0; i < 3; i++) {
		assert.sameValue(eval("x + i"), expected[i]);
	}
}
f(1, [1, 2, 3]);
f(10, [10, 11, 12]);

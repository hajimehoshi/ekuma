// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "10 to an integer power"
flags: [noStrict]
---*/

for (var e = -330; e <= 310; e++) {
	var expected = Number("1e" + e);
	assert.sameValue(Math.pow(10, e), expected);
	assert.sameValue(10 ** e, expected);
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "setter observes old destination"
flags: [noStrict]
---*/

(function() {
	let x = 3, seen;
	const o = {set p(v) { seen = [x, v]; x = 99; }};
	x = o.p = x * 2;
	assert.sameValue(x, 6);
	assert.compareArray(seen, [3, 6]);
})();

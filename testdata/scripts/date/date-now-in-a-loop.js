// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Date.now returns integers in the range of time values, and never goes back in a short loop"
---*/

(function() {
	let previous = Date.now();
	for (let i = 0; i < 4; i++) {
		const t = Date.now();
		assert.sameValue(Number.isInteger(t), true);
		assert.sameValue(t > 0, true);
		assert.sameValue(t <= 8.64e15, true);
		assert.sameValue(t >= previous, true);
		previous = t;
	}
})();

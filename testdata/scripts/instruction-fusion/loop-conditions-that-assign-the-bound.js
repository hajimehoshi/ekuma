// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a do-while condition that compares ++i with an assignment of a captured variable stores the bound"
---*/

const results = (function() {
	let limit = 5;
	function runLt() {
		let i = 0;
		let n = -1;
		const seen = [];
		do {
			seen.push(n);
			if (i === 2) {
				break;
			}
		} while (++i < (n = limit));
		return [i, n, seen];
	}
	function runLe() {
		let i = 0;
		let n = -1;
		const seen = [];
		do {
			seen.push(n);
		} while (++i <= (n = limit));
		return [i, n, seen];
	}
	return [runLt(), runLe()];
})();

assert.compareArray(results.flat(Infinity), [
	2, 5, -1, 5, 5,
	6, 5, -1, 5, 5, 5, 5, 5,
]);

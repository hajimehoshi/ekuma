// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "sums of the results of calls and of captured constants, in branches on instanceof and in loops"
flags: [noStrict]
---*/

const results = (function() {
	function Box(x) { this.x = x; }
	Box.prototype.read = function() { return this.x; };
	function add(x, y) { return x + y; }
	function run(o, s) {
		if (!(o instanceof Box)) return s;
		s += o.read();
		s += add(1, 2);
		add(3, 4);
		if (o instanceof Box) s += o.x;
		return s;
	}
	const loop = (function() {
		const n = 4;
		return function() {
			let s = n;
			for (let i = 0; i < n; i++) {
				s += i;
				if (false) { with ({}) {} }
			}
			for (let i = 0; i <= n; i++) {
				s += i;
				if (false) { with ({}) {} }
			}
			return s;
		};
	})();
	return [loop(), run(new Box(1), 0), run(new Box(2), 1), run({}, 3), run(new Box("a"), "s")];
})();

assert.compareArray(results.flat(Infinity), [
	20, 5, 8, 3, "sa3a",
]);

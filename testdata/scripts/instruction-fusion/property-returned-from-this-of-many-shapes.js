// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a function that returns a property of this reads own and inherited properties, and sees the prototype change"
---*/

const results = (function() {
	function getX() { return this.x; }
	const proto = { x: 42 };
	const inherited = Object.create(proto);
	const ownObjs = [
		{ x: 1 },
		{ a: 0, x: 2 },
		{ b: 0, x: 3 },
		{ c: 0, x: 4 },
		{ d: 0, x: 5 },
		{ e: 0, x: 6 },
		{ f: 0, x: 7 },
		{ g: 0, x: 8 },
		{ h: 0, x: 9 },
		{ i: 0, x: 10 },
	];
	const out = [];
	for (let iter = 0; iter < 3; iter++) {
		out.push(getX.call(inherited));
		for (const o of ownObjs) {
			out.push(getX.call(o));
		}
	}
	proto.x = 99;
	out.push(getX.call(inherited));
	Object.defineProperty(proto, "x", { get() { return 123; } });
	out.push(getX.call(inherited));
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	42, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 42, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 42, 1, 2, 3, 4, 5, 6, 7, 8, 9,
	10, 99, 123,
]);

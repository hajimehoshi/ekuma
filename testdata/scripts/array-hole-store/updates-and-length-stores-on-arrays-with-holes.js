// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "compound updates of holes and stores of the length keep the other holes, which slice, concat and map preserve"
---*/

// Objects are given as their keys and values.
function flatten(v) {
	if (Object(v) !== v) return [v];
	return Array.isArray(v) ? v.flatMap(flatten) : Object.entries(v).flatMap(flatten);
}

const results = (() => {
	const out = [];
	// The elements of a, where a hole is given as "hole".
	function elements(a) {
		return Array.from(a, (v, i) => i in a ? v : "hole");
	}
	function step(a, i, d) {
		const r0 = a[i];
		a[i] += d;
		a[1] += d;
		const lenBefore = a.length;
		a.length = 6;
		a.length = 4;
		const keys = [];
		for (const k in a) keys.push(k);
		return [
			r0,
			a[i],
			a[1],
			lenBefore,
			a.length,
			keys,
			a.join("-"),
			elements(a.slice(0, 4)),
			a.indexOf(3),
			a.includes(undefined),
			elements(a.concat([9])),
			elements(a.map(x => (x === undefined ? -1 : x + 1))),
		];
	}
	for (let iter = 0; iter < 5; iter++) {
		const a = [1, , 3, , 5];
		const b = [{ v: iter }, , "x", , 5];
		out.push(step(a, iter % 4, 2));
		out.push(step(b, 2, "!"));
	}
	return out;
})();

assert.compareArray(flatten(results), [
	1, 3, NaN, 5, 4, "0", "1", "2", "3-NaN-3-", 3, NaN, 3, "hole", 0, true, 3, NaN, 3, "hole", 9, 4, NaN,
	4, "hole",
	"x", "x!", "undefined!", 5, 4, "0", "1", "2", "[object Object]-undefined!-x!-", "v", 0, "undefined!",
	"x!", "hole", -1, true, "v", 0, "undefined!", "x!", "hole", 9, "[object Object]1", "undefined!1",
	"x!1", "hole",
	undefined, NaN, NaN, 5, 4, "0", "1", "2", "1-NaN-3-", 1, NaN, 3, "hole", 2, true, 1, NaN, 3, "hole", 9,
	2, NaN, 4, "hole",
	"x", "x!", "undefined!", 5, 4, "0", "1", "2", "[object Object]-undefined!-x!-", "v", 1, "undefined!",
	"x!", "hole", -1, true, "v", 1, "undefined!", "x!", "hole", 9, "[object Object]1", "undefined!1",
	"x!1", "hole",
	3, 5, NaN, 5, 4, "0", "1", "2", "1-NaN-5-", 1, NaN, 5, "hole", -1, true, 1, NaN, 5, "hole", 9, 2, NaN,
	6, "hole",
	"x", "x!", "undefined!", 5, 4, "0", "1", "2", "[object Object]-undefined!-x!-", "v", 2, "undefined!",
	"x!", "hole", -1, true, "v", 2, "undefined!", "x!", "hole", 9, "[object Object]1", "undefined!1",
	"x!1", "hole",
	undefined, NaN, NaN, 5, 4, "0", "1", "2", "3", "1-NaN-3-NaN", 1, NaN, 3, NaN, 2, false, 1, NaN, 3, NaN,
	9, 2, NaN, 4, NaN,
	"x", "x!", "undefined!", 5, 4, "0", "1", "2", "[object Object]-undefined!-x!-", "v", 3, "undefined!",
	"x!", "hole", -1, true, "v", 3, "undefined!", "x!", "hole", 9, "[object Object]1", "undefined!1",
	"x!1", "hole",
	1, 3, NaN, 5, 4, "0", "1", "2", "3-NaN-3-", 3, NaN, 3, "hole", 0, true, 3, NaN, 3, "hole", 9, 4, NaN,
	4, "hole",
	"x", "x!", "undefined!", 5, 4, "0", "1", "2", "[object Object]-undefined!-x!-", "v", 4, "undefined!",
	"x!", "hole", -1, true, "v", 4, "undefined!", "x!", "hole", 9, "[object Object]1", "undefined!1",
	"x!1", "hole",
]);

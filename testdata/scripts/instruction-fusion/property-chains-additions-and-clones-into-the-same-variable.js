// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a = a.next.next.v, a = (a.x += b) and a = { ...a } read their operands before they assign the variable"
---*/

// Objects are given as their keys and values.
function flatten(v) {
	if (Object(v) !== v) return [v];
	return Array.isArray(v) ? v.flatMap(flatten) : Object.entries(v).flatMap(flatten);
}

const results = (function() {
	function chain(a) {
		a = a.next.next.v;
		return a;
	}
	function propAdd(a, b) {
		a.x += b;
		a.x += 1;
		a.x++;
		a = (a.x += b);
		return a;
	}
	function cloneSelf(a) {
		a = { ...a };
		return a;
	}
	function cloneAfterCall(a, m) {
		const k = m.get("k");
		a = { ...a };
		const b = { ...a, z: k };
		return [a, b];
	}
	function cloneMulti(a, b) {
		const c = { ...a, ...b };
		a = { ...a };
		return [a, c];
	}

	const proto = { v: 99, p: 7 };
	const leaf1 = Object.create(proto);
	leaf1.v = 11;
	const leaf2 = Object.create(proto);
	const o1 = { next: { next: leaf1 }, x: 1, y: 2 };
	const o2 = { next: { next: leaf2 }, x: 10, z: 3 };
	const o3 = { a: 1, b: 2, c: 3 };
	const m = new Map([["k", 42]]);

	const out = [];
	for (let iter = 0; iter < 5; iter++) {
		out.push(chain(o1));
		out.push(chain(o2));
		out.push(propAdd({ x: iter, y: 1 }, 2.5));
		out.push(propAdd({ a: 0, x: iter }, 3));
		out.push(cloneSelf(o3));
		out.push(cloneAfterCall(o3, m));
		out.push(cloneMulti(o3, { b: iter, d: 9 }));
	}
	for (const v of [null, undefined, 123, "hi"]) out.push(Object.keys(cloneSelf(v)).length, cloneSelf(v));
	const withGetter = { a: 1, get b() { return 20; } };
	out.push(cloneSelf(withGetter));
	try {
		chain({ next: null });
	} catch (e) {
		out.push(e.name);
	}
	return out;
})();

assert.compareArray(flatten(results), [
	11, 99, 7, 8,
	"a", 1, "b", 2, "c", 3,
	"a", 1, "b", 2, "c", 3, "a", 1, "b", 2, "c", 3, "z", 42,
	"a", 1, "b", 2, "c", 3, "a", 1, "b", 0, "c", 3, "d", 9,
	11, 99, 8, 9,
	"a", 1, "b", 2, "c", 3,
	"a", 1, "b", 2, "c", 3, "a", 1, "b", 2, "c", 3, "z", 42,
	"a", 1, "b", 2, "c", 3, "a", 1, "b", 1, "c", 3, "d", 9,
	11, 99, 9, 10,
	"a", 1, "b", 2, "c", 3,
	"a", 1, "b", 2, "c", 3, "a", 1, "b", 2, "c", 3, "z", 42,
	"a", 1, "b", 2, "c", 3, "a", 1, "b", 2, "c", 3, "d", 9,
	11, 99, 10, 11,
	"a", 1, "b", 2, "c", 3,
	"a", 1, "b", 2, "c", 3, "a", 1, "b", 2, "c", 3, "z", 42,
	"a", 1, "b", 2, "c", 3, "a", 1, "b", 3, "c", 3, "d", 9,
	11, 99, 11, 12,
	"a", 1, "b", 2, "c", 3,
	"a", 1, "b", 2, "c", 3, "a", 1, "b", 2, "c", 3, "z", 42,
	"a", 1, "b", 2, "c", 3, "a", 1, "b", 4, "c", 3, "d", 9,
	0,
	0,
	0,
	2,
	"0", "h", "1", "i",
	"a", 1, "b", 20,
	"TypeError",
]);

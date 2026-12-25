// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "functions that return new C(a, b) or new C(b, a) see a setter that is added to the prototype and removed again"
---*/

// Objects are given as their keys and values.
function flatten(v) {
	if (Object(v) !== v) return [v];
	return Array.isArray(v) ? v.flatMap(flatten) : Object.entries(v).flatMap(flatten);
}

const results = (function() {
	function Vec(x, y) { this.x = x; this.y = y; }
	globalThis.WrappedVec = Vec;
	function makeVec(a, b) { return new WrappedVec(a, b); }
	function makeVecSwap(a, b) { return new WrappedVec(b, a); }
	function Box(a, b) { this.a = a; this.b = b; }
	function Fwd() { this.init.apply(this, arguments); }
	Fwd.prototype.init = function(x, y) { this.x = x; this.y = y; };
	function chainNew(x, y) {
		return new Box(new Vec(x, y), new Fwd(y, x));
	}
	const out = [];
	for (let i = 0; i < 4; i++) {
		out.push(makeVec(i, i + 1), makeVec(i), makeVecSwap(i, i + 2), chainNew(i, i * 2));
	}
	let setCalls = 0;
	Object.defineProperty(Vec.prototype, "x", {
		set(v) { setCalls += v; },
		configurable: true,
	});
	out.push(makeVec(5, 6), chainNew(3, 4), setCalls);
	delete Vec.prototype.x;
	out.push(makeVec(7, 8));
	return out;
})();

assert.compareArray(flatten(results), [
	"x", 0, "y", 1,
	"x", 0, "y", undefined,
	"x", 2, "y", 0,
	"a", "x", 0, "y", 0, "b", "x", 0, "y", 0,
	"x", 1, "y", 2,
	"x", 1, "y", undefined,
	"x", 3, "y", 1,
	"a", "x", 1, "y", 2, "b", "x", 2, "y", 1,
	"x", 2, "y", 3,
	"x", 2, "y", undefined,
	"x", 4, "y", 2,
	"a", "x", 2, "y", 4, "b", "x", 4, "y", 2,
	"x", 3, "y", 4,
	"x", 3, "y", undefined,
	"x", 5, "y", 3,
	"a", "x", 3, "y", 6, "b", "x", 6, "y", 3,
	"y", 6,
	"a", "y", 4, "b", "x", 4, "y", 3,
	8,
	"x", 7, "y", 8,
]);
delete globalThis.WrappedVec;

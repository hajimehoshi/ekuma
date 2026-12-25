// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "constructors that store their arguments or pass them to a method see a setter on the prototype and a replaced method"
---*/

// Objects are given as their keys and values.
function flatten(v) {
	if (Object(v) !== v) return [v];
	return Array.isArray(v) ? v.flatMap(flatten) : Object.entries(v).flatMap(flatten);
}

const results = (function() {
	function Pt(x, y) {
		this.x = x;
		this.y = y;
	}
	function PtDefault(x, y) {
		this.x = x || 10;
		this.y = y || 20;
		this.tag = "pt";
	}
	function Pair(a, b) {
		this.a = a;
		this.b = b;
	}
	function makeNested(a, b) {
		return new Pair(new Pt(a, b), new PtDefault(b, a));
	}
	function FwdSimple() {
		this.init.apply(this, arguments);
	}
	FwdSimple.prototype.init = function(x, y) {
		this.x = x;
		this.y = y;
	};
	function FwdGeneral() {
		this.init.apply(this, arguments);
	}
	FwdGeneral.prototype.init = function(x, y) {
		this.sum = x + y;
		this.diff = x - y;
	};

	const out = [];
	for (let iter = 0; iter < 5; iter++) {
		out.push(new Pt(iter, iter + 1));
		out.push(new Pt(iter));
		out.push(new PtDefault(0, iter));
		out.push(makeNested(iter, iter * 2));
		out.push(new FwdSimple(iter, iter + 10));
		out.push(new FwdGeneral(iter, iter + 10));
	}
	let setterCalls = 0;
	Object.defineProperty(Pt.prototype, "x", {
		set(v) { setterCalls += v; },
		configurable: true,
	});
	out.push(new Pt(7, 8), setterCalls);

	FwdSimple.prototype.init = function(x, y) {
		this.swapped = y * 100 + x;
	};
	out.push(new FwdSimple(3, 4));
	return out;
})();

assert.compareArray(flatten(results), [
	"x", 0, "y", 1,
	"x", 0, "y", undefined,
	"x", 10, "y", 20, "tag", "pt",
	"a", "x", 0, "y", 0, "b", "x", 10, "y", 20, "tag", "pt",
	"x", 0, "y", 10,
	"sum", 10, "diff", -10,
	"x", 1, "y", 2,
	"x", 1, "y", undefined,
	"x", 10, "y", 1, "tag", "pt",
	"a", "x", 1, "y", 2, "b", "x", 2, "y", 1, "tag", "pt",
	"x", 1, "y", 11,
	"sum", 12, "diff", -10,
	"x", 2, "y", 3,
	"x", 2, "y", undefined,
	"x", 10, "y", 2, "tag", "pt",
	"a", "x", 2, "y", 4, "b", "x", 4, "y", 2, "tag", "pt",
	"x", 2, "y", 12,
	"sum", 14, "diff", -10,
	"x", 3, "y", 4,
	"x", 3, "y", undefined,
	"x", 10, "y", 3, "tag", "pt",
	"a", "x", 3, "y", 6, "b", "x", 6, "y", 3, "tag", "pt",
	"x", 3, "y", 13,
	"sum", 16, "diff", -10,
	"x", 4, "y", 5,
	"x", 4, "y", undefined,
	"x", 10, "y", 4, "tag", "pt",
	"a", "x", 4, "y", 8, "b", "x", 8, "y", 4, "tag", "pt",
	"x", 4, "y", 14,
	"sum", 18, "diff", -10,
	"y", 8,
	7,
	"swapped", 403,
]);

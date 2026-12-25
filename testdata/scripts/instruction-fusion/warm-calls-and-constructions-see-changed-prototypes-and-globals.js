// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "warm calls and constructions see changes of a prototype, of the global that holds the constructor and of Symbol.hasInstance"
---*/

const results = (function() {
	const pProto = { k: 10 };
	const pInh = Object.create(pProto);
	function readK(o) { return o.k; }
	function checkInst(x) { return x instanceof Box; }

	function Box(x, y) { this.x = x; this.y = y; }
	function Pair(a, b) { this.a = a; this.b = b; }
	function FwdSimple() { this.init.apply(this, arguments); }
	FwdSimple.prototype.init = function(x, y) { this.x = x; this.y = y; };
	function FwdComplex() { this.init.apply(this, arguments); }
	FwdComplex.prototype.init = function(x, y) {
		this.sum = x + y;
		this.prod = x * y;
	};
	function makeChained(x, y) {
		return new Pair(new Box(x, y), new FwdSimple(y, x));
	}

	globalThis.WrappedBox = Box;
	function wrapId(a, b) { return new WrappedBox(a, b); }
	function wrapSwap(a, b) { return new WrappedBox(b, a); }

	const out = [];
	for (let i = 0; i < 4; i++) {
		const c = makeChained(i, i + 1);
		const fc = new FwdComplex(i + 2, i + 3);
		const wi = wrapId(i, i * 10);
		const ws = wrapSwap(i, i * 10);
		out.push(
			readK({ k: i }),
			readK(pInh),
			checkInst(wi),
			checkInst({}),
			c.a.x, c.a.y, c.b.x, c.b.y,
			fc.sum, fc.prod,
			wi.x, wi.y,
			ws.x, ws.y
		);
	}

	pProto.k = 99;
	out.push(readK(pInh));
	Object.defineProperty(pProto, "k", { get() { return 123; }, configurable: true });
	out.push(readK(pInh));

	let setterHits = 0;
	Object.defineProperty(Box.prototype, "x", {
		set(v) { setterHits += v; },
		configurable: true,
	});
	const afterSetterWrap = wrapId(5, 6);
	const afterSetterChain = makeChained(7, 8);
	out.push(afterSetterWrap.x, afterSetterWrap.y, afterSetterChain.a.x, afterSetterChain.a.y, setterHits);
	delete Box.prototype.x;

	globalThis.WrappedBox = function(a, b) { this.x = a + 100; this.y = b + 200; };
	const rebound = wrapId(1, 2);
	out.push(rebound.x, rebound.y);

	Object.defineProperty(Box, Symbol.hasInstance, {
		value() { return true; },
		configurable: true,
	});
	out.push(checkInst({}));

	return out;
})();

assert.compareArray(results.flat(Infinity), [
	0, 10, true, false, 0, 1, 1, 0, 5, 6, 0, 0, 0, 0, 1, 10, true, false, 1, 2, 2, 1, 7, 12, 1, 10, 10, 1,
	2, 10, true, false, 2, 3, 3, 2, 9, 20, 2, 20, 20, 2, 3, 10, true, false, 3, 4, 4, 3, 11, 30, 3, 30, 30,
	3, 99, 123, undefined, 6, undefined, 8, 12, 101, 202, true,
]);
delete globalThis.WrappedBox;

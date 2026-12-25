// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "functions that forward a call to a method of a property pass the arguments and return the result"
---*/

const results = (function() {
	let counter = 10;
	globalThis.smallFunctionG1 = 3;
	globalThis.smallFunctionG2 = 16;
	globalThis.smallFunctionObj = { limit: 7 };
	function retConst() { return 42; }
	function retParam(a, b) { return b; }
	function stepUp() { counter += 2; }
	function addNum(a, b) { return a + b; }
	function subNum(a, b) { return a - b; }
	function mulNum(a, b) { return a * b; }
	function paramProp(o) { return o.v; }
	function isArr(x) { return x instanceof Array; }
	function thisPropLen() { return this.items.length; }
	function thisPropIdx(i) { return this.items[i]; }
	function thisPropSetG() { this.flag = smallFunctionG1; }
	function thisPropBitG() { this.bits = this.bits | smallFunctionG1; }
	function thisPropSetC() { this.tag = 55; }
	function thisPropBitOrEq() { return (this.bits & smallFunctionG1) !== 0 || this.bits === smallFunctionG2; }
	function thisPropCmpG() { return this.val === smallFunctionObj.limit; }
	function forwardLen() { return this.inner.len(); }
	function forwardIdx(i) { return this.inner.idx(i); }
	function forwardGet() { return this.inner.get(); }
	function forwardTwice() { return this.outer.fwd(); }
	function forwardFramed(i) { return this.inner.framed(i); }
	function thisPropSel() { return this.val === smallFunctionObj.limit ? this.left : this.right; }

	const proto = { v: 99 };
	const inh = Object.create(proto);
	const recv = {
		items: [10, "twenty", 30],
		flag: 0,
		bits: 4,
		tag: 0,
		val: 7,
		left: "L",
		right: "R",
	};
	recv.inner = { items: recv.items, len: thisPropLen, idx: thisPropIdx, get() { return this.items; }, framed(i) { return [i, this.items.length]; } };
	recv.outer = { inner: recv.inner, fwd: forwardLen };
	const out = [];
	for (let iter = 0; iter < 4; iter++) {
		stepUp();
		thisPropSetG.call(recv);
		thisPropBitG.call(recv);
		thisPropSetC.call(recv);
		out.push(
			retConst(),
			retParam(1, 2),
			retParam(1),
			counter,
			addNum(3, 4),
			subNum(10, 3),
			mulNum(6, 7),
			paramProp({ v: iter }),
			paramProp(inh),
			isArr([1]),
			isArr({}),
			thisPropLen.call(recv),
			thisPropIdx.call(recv, 1),
			recv.flag,
			recv.bits,
			recv.tag,
			thisPropBitOrEq.call(recv),
			thisPropCmpG.call(recv),
			thisPropSel.call(recv),
			forwardLen.call(recv),
			forwardIdx.call(recv, iter),
			forwardIdx.call(recv, iter, 1),
			forwardIdx.call(recv),
			forwardGet.call(recv),
			forwardTwice.call(recv),
			forwardFramed.call(recv, iter)
		);
		recv.val = iter;
	}
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	42, 2, undefined, 12, 7, 7, 42, 0, 99, true, false, 3, "twenty", 3, 7, 55, true, true, "L", 3, 10, 10,
	undefined,
	10, "twenty", 30,
	3,
	0, 3,
	42, 2, undefined, 14, 7, 7, 42, 1, 99, true, false, 3, "twenty", 3, 7, 55, true, false, "R", 3,
	"twenty", "twenty", undefined,
	10, "twenty", 30,
	3,
	1, 3,
	42, 2, undefined, 16, 7, 7, 42, 2, 99, true, false, 3, "twenty", 3, 7, 55, true, false, "R", 3, 30, 30,
	undefined,
	10, "twenty", 30,
	3,
	2, 3,
	42, 2, undefined, 18, 7, 7, 42, 3, 99, true, false, 3, "twenty", 3, 7, 55, true, false, "R", 3,
	undefined, undefined, undefined,
	10, "twenty", 30,
	3,
	3, 3,
]);

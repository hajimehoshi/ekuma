// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "functions that return a constant, a parameter, a property, an element or a comparison, or that store one property, give the same values as larger ones"
flags: [noStrict]
---*/

const results = (function() {
	globalThis.smallFunctionG1 = 5;
	globalThis.smallFunctionG2 = 12;
	globalThis.smallFunctionObj = { tag: 7 };

	let up = 0;
	function leafConst() { return 123; }
	function leafParam(a, b) { return b; }
	function leafStep() { ++up; }
	function leafAdd(a, b) { return a + b; }
	function leafSub(a, b) { return a - b; }
	function leafMul(a, b) { return a * b; }
	function leafParamProp(a) { return a.x; }
	function leafThisLen() { return this.arr.length; }
	function leafThisIdx(i) { return this.arr[i]; }
	function leafCmp(a, b) { return a.x < b.x; }
	function leafSetGlobal() { this.v = smallFunctionG1; }
	function leafBitGlobal() { this.v = this.v | smallFunctionG1; }
	function leafSetConst() { this.v = 99; }
	function leafBitOrEq() { return (this.v & smallFunctionG1) !== 0 || this.v === smallFunctionG2; }
	function leafCmpGlobalProp() { return this.v === smallFunctionObj.tag; }
	function leafSelect() { return this.v === smallFunctionObj.tag ? this.a : this.b; }
	function retProp() { return this.p; }

	const proto = { x: 77, p: 88 };
	const own1 = { x: 10, p: 11, v: 4, a: "yes", b: "no" };
	const own2 = { y: 1, x: 20, p: 22, v: 7, a: "eq", b: "ne" };
	const inh = Object.create(proto);
	const withNumbers = { arr: [1.5, 2.5, 3.5] };
	const withIntegers = { arr: [10, 20, 30] };
	const withMixed = { arr: [1, "two", 3] };

	const out = [];
	for (let iter = 0; iter < 5; iter++) {
		let a = iter + 1;
		a = leafConst();
		a = leafParam(a, iter + 2);
		leafStep();
		a = leafAdd(a, a);
		a = leafSub(a, iter);
		a = leafMul(a, 2);
		const p1 = leafParamProp(own1);
		const p2 = leafParamProp(inh);
		const l1 = leafThisLen.call(withNumbers);
		const i1 = leafThisIdx.call(withNumbers, iter % 3);
		const i2 = leafThisIdx.call(withIntegers, iter % 3);
		const i3 = leafThisIdx.call(withMixed, iter % 3);
		const c1 = leafCmp(own1, own2);
		const c2 = leafCmp(own2, own1);

		const target = { v: iter, a: "A" + iter, b: "B" + iter };
		leafSetGlobal.call(target);
		const afterSetG = target.v;
		target.v = iter * 3;
		leafBitGlobal.call(target);
		const afterBitG = target.v;
		const bOrE1 = leafBitOrEq.call({ v: 12 });
		const bOrE2 = leafBitOrEq.call({ v: 2 });
		const cmpG1 = leafCmpGlobalProp.call(own2);
		const cmpG2 = leafCmpGlobalProp.call(own1);
		const sel1 = leafSelect.call(own2);
		const sel2 = leafSelect.call(own1);
		leafSetConst.call(target);

		const rOwn1 = retProp.call(own1);
		const rOwn2 = retProp.call(own2);
		const rInh = retProp.call(inh);

		out.push([a, up, p1, p2, l1, i1, i2, i3, c1, c2, afterSetG, afterBitG, target.v, bOrE1, bOrE2, cmpG1, cmpG2, sel1, sel2, rOwn1, rOwn2, rInh]);
	}
	// Missing arguments, a changed prototype and a this value of null.
	out.push(leafAdd(1), leafAdd("a", "b"), leafParam(1), leafParamProp(own2));
	proto.p = 999;
	out.push(retProp.call(inh));
	try {
		retProp.call(null);
	} catch (e) {
		out.push(e.name);
	}
	delete globalThis.smallFunctionG1;
	delete globalThis.smallFunctionG2;
	delete globalThis.smallFunctionObj;
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	8, 1, 10, 77, 3, 1.5, 10, 1, true, false, 5, 5, 99, true, false, true, false, "eq", "no", 11, 22, 88,
	10, 2, 10, 77, 3, 2.5, 20, "two", true, false, 5, 7, 99, true, false, true, false, "eq", "no", 11, 22,
	88,
	12, 3, 10, 77, 3, 3.5, 30, 3, true, false, 5, 7, 99, true, false, true, false, "eq", "no", 11, 22, 88,
	14, 4, 10, 77, 3, 1.5, 10, 1, true, false, 5, 13, 99, true, false, true, false, "eq", "no", 11, 22, 88,
	16, 5, 10, 77, 3, 2.5, 20, "two", true, false, 5, 13, 99, true, false, true, false, "eq", "no", 11, 22,
	88,
	NaN, "ab", undefined, 20, 999,
]);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Static private elements are installed on the replacement class"
---*/

let origF, newF, hasDuringDec, accessGet, accessHas;
function classDec(v) {
	origF = v;
	hasDuringDec = accessHas(v);
	newF = class Sub extends v {};
	return newF;
}
function pmDec(v, ctx) {
	accessHas = ctx.access.has;
}
function accDec(v, ctx) {
	accessGet = ctx.access.get;
}
let rOrig, rNew, rBlock, rPub;
@classDec
class C {
	@pmDec static #pm() { return "OK"; }
	@accDec static accessor #a = 42;
	static accessor pub = 7;
	static {
		try { rOrig = origF.#a; } catch (e) { rOrig = e.name; }
		try { rNew = newF.#a; } catch (e) { rNew = e.name; }
		try { rBlock = this.#pm(); } catch (e) { rBlock = e.name; }
		rPub = this.pub;
	}
}
assert.sameValue(hasDuringDec, false);
assert.sameValue(accessHas(origF), false);
assert.sameValue(accessHas(C), true);
assert.sameValue(rOrig, "TypeError");
assert.sameValue(rNew, 42);
assert.sameValue(accessGet(C), 42);
assert.sameValue(rBlock, "OK");
assert.sameValue(rPub, 7);

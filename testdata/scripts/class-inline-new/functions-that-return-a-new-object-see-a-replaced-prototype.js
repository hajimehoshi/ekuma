// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a function that returns new C(a, b) passes missing arguments as undefined, can be called with new, and sees a replaced prototype"
---*/

function Pair(car, cdr) {
	this.car = car;
	this.cdr = cdr;
}
Pair.prototype.tag = 7;
function cons(car, cdr) {
	return new Pair(car, cdr);
}
function swapCons(a, b) {
	return new Pair(b, a);
}
function emptyPair() {
	return new Pair();
}

for (let i = 0; i < 20; i++) {
	const p = cons(i, i + 1);
	assert.sameValue(p instanceof Pair, true);
	assert.compareArray([p.car, p.cdr, p.tag], [i, i + 1, 7]);
	const s = swapCons(10, 20);
	assert.compareArray([s.car, s.cdr], [20, 10]);
	const m = cons(99);
	assert.compareArray([m.car, m.cdr], [99, undefined]);
	const e = emptyPair();
	assert.compareArray([e.car, e.cdr], [undefined, undefined]);
}

const viaNew = new cons(3, 4);
assert.sameValue(viaNew instanceof Pair, true);
assert.compareArray([viaNew.car, viaNew.cdr], [3, 4]);

Pair.prototype = { tag: 42 };
const p = cons(5, 6);
assert.sameValue(p instanceof Pair, true);
assert.sameValue(p.tag, 42);

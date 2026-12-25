// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "plain objects with numbers at many indices keep their named properties, order, holes, deletions and prototype setters"
---*/

function withNumbers(n) {
	const o = {};
	o.t = n;
	o.s = 0;
	for (let i = 0; i < n; i++) {
		o[i] = i * 3 + 1;
	}
	o.a = 10;
	o.b = 20;
	o.c = 30;
	o.d = 40;
	o.e = 50;
	return o;
}
const long = withNumbers(20);
long[0] = 100.5;
long[20] = 200;
let sum = 0;
for (let i = 0; i <= 20; i++) sum += long[i];
// 100.5 + 200 + the sum of 3 * i + 1 for i from 1 to 19.
assert.sameValue(sum, 889.5);
assert.sameValue(long.t + long.s + long.a + long.b + long.c + long.d + long.e, 170);
assert.compareArray(Object.keys(long), [
	"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13", "14", "15", "16", "17", "18", "19", "20",
	"t", "s", "a", "b", "c", "d", "e",
]);
const clone = { ...long };
assert.sameValue(clone[0], 100.5);
assert.sameValue(clone[20], 200);
assert.sameValue(clone.e, 50);

const literal = {
	0: 10, 1: 11, 2: 12, 3: 13, 4: 14, 5: 15, 6: 16, 7: 17,
	8: 18, 9: 19, 10: 20, 11: 21, 12: 22, 13: 23, 14: 24, 15: 25,
	16: 26, 17: 27, 0: 99, tag: "ok",
};
assert.sameValue(literal[0], 99);
assert.sameValue(literal[17], 27);
assert.sameValue(literal.tag, "ok");

function integers(n) {
	const o = { label: "x" };
	for (let i = 0; i < n; i++) o[i] = i;
	return o;
}
// A store far past the last index, and one that leaves a gap.
const far = integers(20);
far[1000] = 42;
assert.compareArray([far[0], far[19], far[20], far[1000], far.label], [0, 19, undefined, 42, "x"]);
assert.sameValue(Object.keys(far).length, 22);
const gap = integers(20);
gap[23] = 99;
assert.compareArray([gap[19], 20 in gap, 22 in gap, gap[23], gap.label], [19, false, false, 99, "x"]);

// Values that are not numbers.
const string = integers(20);
string[5] = "five";
assert.compareArray([string[4], string[5], string[6], string.label], [4, "five", 6, "x"]);
const object = integers(20);
object[20] = { nested: true };
assert.compareArray([object[19], object[20].nested, object.label], [19, true, "x"]);

const deleted = integers(18);
assert.sameValue(delete deleted[0], true);
assert.sameValue(delete deleted[7], true);
assert.sameValue(delete deleted[17], true);
assert.compareArray([0 in deleted, 7 in deleted, 17 in deleted, 8 in deleted], [false, false, false, true]);
assert.compareArray([deleted[0], deleted[7], deleted[8], deleted[17], deleted.label], [undefined, undefined, 8, undefined, "x"]);
const remaining = ["1", "2", "3", "4", "5", "6", "8", "9", "10", "11", "12", "13", "14", "15", "16", "label"];
assert.compareArray(Object.keys(deleted), remaining);
const enumerated = [];
for (const k in deleted) enumerated.push(k);
assert.compareArray(enumerated, remaining);

// A prototype whose setters a store to a new index calls, unlike one to an own index.
const log = [];
const setters = integers(20);
Object.setPrototypeOf(setters, Object.defineProperties({}, {
	20: { get() { return 777; }, set(v) { log.push("20:" + v); } },
	5: { set(v) { log.push("5:" + v); } },
}));
setters[5] = 55;
setters[20] = 123;
let index = 20;
setters[index] = 456;
assert.compareArray([setters[5], setters[20], 20 in setters, Object.hasOwn(setters, 20)], [55, 777, true, false]);

const child = Object.create(integers(20));
const inherited = child[3];
child[3] = 999;
assert.compareArray([inherited, child[3], Object.getPrototypeOf(child)[3]], [3, 999, 3]);

const plain = integers(20);
Object.defineProperty(Object.prototype, 20, {
	configurable: true,
	get() { return 888; },
	set(v) { log.push("Object.prototype 20:" + v); },
});
try {
	plain[20] = 321;
	plain[index] = 654;
	assert.sameValue(plain[20], 888);
	assert.sameValue(Object.hasOwn(plain, 20), false);
} finally {
	delete Object.prototype[20];
}
assert.compareArray(log, ["20:123", "20:456", "Object.prototype 20:321", "Object.prototype 20:654"]);

function sumOfThree(o, i0, i1, i2, s) {
	s += o[++i0];
	s += o[++i1];
	s += o[++i2];
	return [s, i0, i1, i2, o.tag];
}
const fractions = { tag: "plain" };
for (let k = 0; k < 30; k++) fractions[k] = k + 0.5;
assert.compareArray(sumOfThree(fractions, 0, 10, 20, 100), [134.5, 1, 11, 21, "plain"]);
assert.compareArray(sumOfThree(fractions, 0, 10, 29, 100), [NaN, 1, 11, 30, "plain"]);

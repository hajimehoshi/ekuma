// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.prototype.filter creates its result from the species read before the first call, and sees the changes that callbacks make to the elements"
---*/

const srcInts = [];
for (let i = 0; i < 300; i++) srcInts.push(i);
const emptyRes = srcInts.filter(() => false);
assert.sameValue(Array.isArray(emptyRes), true);
assert.sameValue(emptyRes.length, 0);
const intRes = srcInts.filter((v) => v % 2 === 0);
assert.sameValue(intRes.length, 150);
assert.sameValue(intRes[0], 0);
assert.sameValue(intRes[149], 298);
const srcNums = [];
for (let i = 0; i < 200; i++) srcNums.push(i + 0.25);
const numRes = srcNums.filter((v) => v < 150);
assert.sameValue(numRes.length, 150);
assert.sameValue(numRes[0], 0.25);
assert.sameValue(numRes[149], 149.25);
const mixedRes = [1, "a", true, null, undefined, { x: 1 }].filter((_, i) => i % 2 === 1);
assert.sameValue(mixedRes.length, 3);
assert.sameValue(mixedRes[0], "a");
assert.sameValue(mixedRes[1], null);
assert.sameValue(mixedRes[2].x, 1);

class SubArray extends Array {}
const sub = new SubArray(1, 2, 3, 4);
const subRes = sub.filter((x) => x % 2 === 0);
assert.sameValue(subRes instanceof SubArray, true);
assert.compareArray(subRes, [2, 4]);

const speciesCalls = [];
class SpeciesArray extends Array {
	static get [Symbol.species]() {
		return function CustomCtor(len) {
			speciesCalls.push(len);
			return { tag: "custom", initialLen: len };
		};
	}
}
const sp = new SpeciesArray(10, 20, 30);
const spRes = sp.filter((x) => x >= 20);
assert.compareArray(speciesCalls, [0]);
assert.sameValue(spRes.tag, "custom");
assert.sameValue(spRes[0], 20);
assert.sameValue(spRes[1], 30);
assert.sameValue(2 in spRes, false);

// A species of null creates a plain array.
class NullSpeciesArray extends Array {
	static get [Symbol.species]() { return null; }
}
const nullSpRes = new NullSpeciesArray(1, 2, 3).filter((x) => x > 1);
assert.sameValue(Object.getPrototypeOf(nullSpRes), Array.prototype);
assert.sameValue(nullSpRes instanceof NullSpeciesArray, false);
assert.compareArray(nullSpRes, [2, 3]);

class BadSpeciesArray extends Array {
	static get [Symbol.species]() { return {}; }
}
assert.throws(TypeError, () => new BadSpeciesArray(1).filter(() => true));

// An array-like object that is not an array creates a plain array.
const arrayLikeRes = Array.prototype.filter.call({ length: 4, 0: "a", 2: "c", 3: "d" }, (v) => v !== "c");
assert.sameValue(Array.isArray(arrayLikeRes), true);
assert.compareArray(arrayLikeRes, ["a", "d"]);

const ownCtorArr = [1, 2, 3];
ownCtorArr.constructor = { [Symbol.species]: function () { return { ownCtor: true }; } };
const ownCtorRes = ownCtorArr.filter((x) => x > 1);
assert.sameValue(ownCtorRes.ownCtor, true);
assert.sameValue(ownCtorRes[0], 2);
assert.sameValue(ownCtorRes[1], 3);

// Callbacks that change the array.
{
	const a = [1, 2, 3, 4, 5, 6];
	const out = a.filter((v, i, arr) => {
		if (i === 0) {
			arr.push(999); // Not visited: the length is read first.
			arr[1] = 20;
			delete arr[2];
		}
		if (i === 3) {
			arr.length = 4;
		}
		return true;
	});
	assert.compareArray(out, [1, 20, 4]);
}
{
	const a = [];
	for (let i = 0; i < 160; i++) a.push(i);
	const out = a.filter((v, i, arr) => {
		if (i === 5) {
			arr[10] = "boxed";
			arr.constructor = {
				[Symbol.species]() { throw new Error("species must not be re-evaluated"); },
			};
		}
		return i === 5 || i === 10 || i === 159;
	});
	assert.sameValue(Array.isArray(out), true);
	assert.compareArray(out, [5, "boxed", 159]);
}

// Callbacks that change Array.prototype.
{
	let protoSetterCalls = 0;
	const a = [10, , 30, 40];
	let out;
	try {
		out = a.filter((v, i) => {
			if (i === 0) {
				// The result defines its elements, so it does not call the setter. The hole at 1
				// is visited, because Array.prototype has the element by then.
				Object.defineProperty(Array.prototype, 0, {
					configurable: true,
					set() { protoSetterCalls++; },
					get() { return -1; },
				});
				Array.prototype[1] = 20;
			}
			return true;
		});
	} finally {
		delete Array.prototype[0];
		delete Array.prototype[1];
	}
	assert.sameValue(protoSetterCalls, 0);
	assert.compareArray(out, [10, 20, 30, 40]);
}

// The constructor and the species are read before the first call.
{
	const origCtor = Array.prototype.constructor;
	const origSpecies = Object.getOwnPropertyDescriptor(Array, Symbol.species);
	let out;
	try {
		out = [1, 2, 3].filter((v, i) => {
			if (i === 0) {
				Array.prototype.constructor = function () { throw new Error("should not call mutated ctor"); };
				Object.defineProperty(Array, Symbol.species, {
					configurable: true,
					get() { throw new Error("should not read mutated species"); },
				});
			}
			return v >= 2;
		});
	} finally {
		Array.prototype.constructor = origCtor;
		Object.defineProperty(Array, Symbol.species, origSpecies);
	}
	assert.sameValue(Array.isArray(out), true);
	assert.compareArray(out, [2, 3]);
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.prototype.flat and flatMap read the species once before the elements, and accept array-like objects and proxies"
---*/

// The elements that expected lacks are holes.
function assertElements(actual, expected) {
	assert.sameValue(actual.length, expected.length);
	for (let i = 0; i < expected.length; i++) {
		assert.sameValue(Object.hasOwn(actual, i), Object.hasOwn(expected, i));
		assert.sameValue(actual[i], expected[i]);
	}
}

// The conversion of the depth comes before the species.
let speciesCalled = 0;
class CustomDepthSpecies extends Array {}
const mutArr = [[1, 2], [3]];
const depthObj = {
	valueOf() {
		mutArr.constructor = {
			[Symbol.species]: function (len) {
				speciesCalled++;
				return new CustomDepthSpecies(len);
			}
		};
		return 1;
	}
};
const mutRes = mutArr.flat(depthObj);
assert.sameValue(speciesCalled, 1);
assert.sameValue(mutRes instanceof CustomDepthSpecies, true);
assertElements(Array.from(mutRes), [1, 2, 3]);

// The callback changes the constructor too late.
const lateMut = [1, 2];
const lateMutRes = lateMut.flatMap(x => {
	lateMut.constructor = { [Symbol.species]: CustomDepthSpecies };
	return [x, x * 10];
});
assert.sameValue(lateMutRes instanceof CustomDepthSpecies, false);
assert.sameValue(lateMutRes instanceof Array, true);
assertElements(lateMutRes, [1, 10, 2, 20]);

const subSpeciesArgs = [];
class SubArray extends Array {
	static get [Symbol.species]() {
		return function (...args) {
			subSpeciesArgs.push(args);
			return new SubArray(...args);
		};
	}
}
const sub = new SubArray([1, 2], [3, 4]);
const subFlat = sub.flat();
assert.sameValue(subFlat instanceof SubArray, true);
assertElements(Array.from(subFlat), [1, 2, 3, 4]);
const subFlatMap = sub.flatMap(x => x);
assert.sameValue(subFlatMap instanceof SubArray, true);
assertElements(Array.from(subFlatMap), [1, 2, 3, 4]);
assert.sameValue(subSpeciesArgs.length, 2);
assert.sameValue(subSpeciesArgs[0].length, 1);
assert.sameValue(subSpeciesArgs[0][0], 0);
assert.sameValue(subSpeciesArgs[1].length, 1);
assert.sameValue(subSpeciesArgs[1][0], 0);

const arrayLike = { length: 4, 0: [1, 2], 2: 3, 3: [4, , 5] };
assertElements(Array.prototype.flat.call(arrayLike), [1, 2, 3, 4, 5]);
assertElements(Array.prototype.flatMap.call({ length: 4, 0: 10, 2: 20 }, (v, i) => [i, v]), [0, 10, 2, 20]);

const proxyLog = [];
const proxiedReceiver = new Proxy([[1, 2], [3]], {
	get(t, p, r) {
		proxyLog.push("get:" + String(p));
		return Reflect.get(t, p, r);
	},
	has(t, p) {
		proxyLog.push("has:" + String(p));
		return Reflect.has(t, p);
	}
});
assertElements(Array.prototype.flat.call(proxiedReceiver), [1, 2, 3]);
assert.sameValue(proxyLog[0], "get:length");
assert.sameValue(proxyLog.includes("has:0"), true);
assert.sameValue(proxyLog.includes("get:0"), true);

const proxiedInner = new Proxy([7, 8], {});
assertElements([proxiedInner, 9].flat(), [7, 8, 9]);
assertElements([1].flatMap(() => proxiedInner), [7, 8]);

// Only a depth of at least 1 asks whether the revoked proxy is an array.
const rev = Proxy.revocable([1], {});
rev.revoke();
const depth0Rev = [rev.proxy].flat(0);
assert.compareArray(depth0Rev, [rev.proxy]);
assert.throws(TypeError, () => [rev.proxy].flat(1));

class SpeciesArray extends Array {
	static get [Symbol.species]() { return SpeciesArray; }
}
const sp = new SpeciesArray([1, 2], [3, 4]);
const spFlat = sp.flat();
assert.sameValue(spFlat instanceof SpeciesArray, true);
assert.compareArray(spFlat, [1, 2, 3, 4]);

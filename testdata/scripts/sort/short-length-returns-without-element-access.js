// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.prototype.sort returns the converted receiver without element access when length < 2"
---*/

// Frozen arrays of length 0 and 1 return the receiver without throwing.
const frozen0 = Object.freeze([]);
assert.sameValue(frozen0.sort(), frozen0);

const frozen1 = Object.freeze([7]);
assert.sameValue(frozen1.sort(), frozen1);
assert.sameValue(frozen1.sort(() => { throw new Error("comparator should not run"); }), frozen1);

// Proxy over length 0 and length 1 observes only a single length get.
function makeRecordingProxy(target, log) {
	return new Proxy(target, new Proxy({}, {
		get(_, trap) {
			return function (t, prop, ...rest) {
				log.push(trap + ":" + String(prop));
				return Reflect[trap](t, prop, ...rest);
			};
		}
	}));
}

for (const target of [[], [7]]) {
	const log = [];
	const proxy = makeRecordingProxy(target, log);
	const res = Array.prototype.sort.call(proxy);
	assert.sameValue(res, proxy);
	assert.compareArray(log, ["get:length"]);
}

// Comparator validation runs before receiver conversion and length read.
{
	const log = [];
	const proxy = makeRecordingProxy([7], log);
	assert.throws(TypeError, () => Array.prototype.sort.call(proxy, 123));
	assert.compareArray(log, []);
}
assert.throws(TypeError, () => Array.prototype.sort.call(null));
assert.throws(TypeError, () => Array.prototype.sort.call(undefined));

// Receiver conversion returns the boxed object for primitive receivers with length < 2.
{
	const boxedStr = Array.prototype.sort.call("a");
	assert.sameValue(typeof boxedStr, "object");
	assert.sameValue(boxedStr instanceof String, true);
	assert.sameValue(boxedStr.valueOf(), "a");

	const boxedNum = Array.prototype.sort.call(42);
	assert.sameValue(typeof boxedNum, "object");
	assert.sameValue(boxedNum instanceof Number, true);
	assert.sameValue(boxedNum.valueOf(), 42);
}

// Length getter errors still propagate.
{
	const sentinel = {};
	const obj = {
		get length() {
			throw sentinel;
		}
	};
	let caught;
	try {
		Array.prototype.sort.call(obj);
	} catch (e) {
		caught = e;
	}
	assert.sameValue(caught, sentinel);
}

// Inherited index 0 on a length-1 array-like object is not materialized as own.
{
	const proto = { 0: "a", length: 1 };
	const obj = Object.create(proto);
	const res = Array.prototype.sort.call(obj);
	assert.sameValue(res, obj);
	assert.sameValue(Object.prototype.hasOwnProperty.call(obj, "0"), false);
}

// Array.prototype.toSorted still reads element 0 for length 1.
{
	const log = [];
	const proxy = makeRecordingProxy([7], log);
	const res = Array.prototype.toSorted.call(proxy);
	assert.compareArray(res, [7]);
	assert.compareArray(log, ["get:length", "get:0"]);
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Reflect.apply checks its target first, reads the length and the elements of its argument list in order, and calls native, bound and proxy targets"
---*/

assert.throws(TypeError, () => Reflect.apply(42, null, null));
assert.throws(TypeError, () => Reflect.apply({}, null, []));
assert.throws(TypeError, () => Reflect.apply(new Proxy({}, {}), null, []));

function id(x) { return x; }
assert.throws(TypeError, () => Reflect.apply(id, null));
assert.throws(TypeError, () => Reflect.apply(id, null, undefined));
assert.throws(TypeError, () => Reflect.apply(id, null, null));
assert.throws(TypeError, () => Reflect.apply(id, null, 123));
assert.throws(TypeError, () => Reflect.apply(id, null, "abc"));

const ints = [];
for (let i = 0; i < 200; i++) ints.push(i);
const nums = [];
for (let i = 0; i < 200; i++) nums.push(i + 0.5);
const mixed = ["a", 1, true, null, undefined, { k: 2 }];

function sumWithThis() {
	let s = this.base;
	for (let i = 0; i < arguments.length; i++) s += arguments[i];
	return s;
}
const wantInts = 199 * 200 / 2;
const wantNums = wantInts + 200 * 0.5;
const rInts = Reflect.apply(sumWithThis, { base: 10 }, ints);
assert.sameValue(rInts, wantInts + 10);
const rNums = Reflect.apply(sumWithThis, { base: 10 }, nums);
assert.sameValue(rNums, wantNums + 10);

const rNative = Reflect.apply(Math.max, null, ints);
assert.sameValue(rNative, 199);

const boundSum = sumWithThis.bind({ base: 100 }, 5, 7);
const rBound = Reflect.apply(boundSum, { base: 999 }, ints);
assert.sameValue(rBound, wantInts + 100 + 5 + 7);

let proxySeenThis = null;
const proxyTarget = new Proxy(sumWithThis, {
	apply(target, thisArg, argArray) {
		proxySeenThis = thisArg;
		return target.apply(thisArg, argArray);
	},
});
const receiver = { base: 3 };
const rProxyTarget = Reflect.apply(proxyTarget, receiver, ints);
assert.sameValue(rProxyTarget, wantInts + 3);
assert.sameValue(proxySeenThis, receiver);

class C {}
assert.throws(TypeError, () => Reflect.apply(C, null, ints));

const rMixed = Reflect.apply(function() {
	return [arguments.length, arguments[0], arguments[1], arguments[2], arguments[3], arguments[4], arguments[5].k];
}, null, mixed);
assert.compareArray(rMixed, [6, "a", 1, true, null, undefined, 2]);

// The function changes the argument list after it was read.
const snap = [10, 20, 30];
const rSnap = Reflect.apply(function(a, b, c) {
	snap[0] = 999;
	snap.length = 0;
	return a + b + c + arguments[2];
}, null, snap);
assert.sameValue(rSnap, 90);

// A hole calls the getter of the prototype.
const sparseProto = {};
let protoHoleGetterCalls = 0;
Object.defineProperty(sparseProto, 1, {
	get() {
		protoHoleGetterCalls++;
		return 42;
	},
	configurable: true,
});
const sparse = [1, , 3];
Object.setPrototypeOf(sparse, sparseProto);
const rSparse = Reflect.apply(function(a, b, c) { return a + b + c; }, null, sparse);
assert.sameValue(rSparse, 46);
assert.sameValue(protoHoleGetterCalls, 1);

// An own element does not call the getter of the prototype.
const denseWithProto = [10, 20, 30];
Object.setPrototypeOf(denseWithProto, sparseProto);
const rDenseProto = Reflect.apply(function(a, b, c) { return a + b + c; }, null, denseWithProto);
assert.sameValue(rDenseProto, 60);
assert.sameValue(protoHoleGetterCalls, 1);

let ownGetterCalls = 0;
const withGetter = [1, 2, 3];
Object.defineProperty(withGetter, 1, {
	get() {
		ownGetterCalls++;
		return 20;
	},
	configurable: true,
});
const rGetter = Reflect.apply(function(a, b, c) { return a + b + c; }, null, withGetter);
assert.sameValue(rGetter, 24);
assert.sameValue(ownGetterCalls, 1);

const arrayLike = { 0: "x", 1: "y", 2: "z", length: 3 };
const rArrayLike = Reflect.apply(function(a, b, c) { return a + b + c; }, null, arrayLike);
assert.sameValue(rArrayLike, "xyz");

const trapLog = [];
const proxyArgs = new Proxy([7, 8], {
	get(target, prop, receiver) {
		trapLog.push(String(prop));
		return Reflect.get(target, prop, receiver);
	},
});
const rProxyArgs = Reflect.apply(function(a, b) { return a * 10 + b; }, null, proxyArgs);
assert.sameValue(rProxyArgs, 78);
assert.compareArray(trapLog, ["length", "0", "1"]);

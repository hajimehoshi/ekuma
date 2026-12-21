// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Argument lists read index zero before reporting size limits and use the correct error realm"
flags: [onlyStrict]
---*/

const other = $262.createRealm().global;
function id() { return arguments.length; }
class Ctor {}
function tailApply(list) { return id.apply(null, list); }
function tailReflectApply(list) { return Reflect.apply(id, null, list); }
function crossApply(list) { return other.Function.prototype.apply.call(id, null, list); }
function crossReflectApply(list) { return other.Reflect.apply(id, null, list); }

function checkGetter(makeList) {
	assert.throws(TypeError, () => id.apply(null, makeList()));
	assert.throws(TypeError, () => Reflect.apply(id, null, makeList()));
	assert.throws(TypeError, () => Reflect.construct(Ctor, makeList()));
	assert.throws(TypeError, () => tailApply(makeList()));
	assert.throws(TypeError, () => tailReflectApply(makeList()));
	assert.throws(TypeError, () => crossApply(makeList()));
	assert.throws(TypeError, () => crossReflectApply(makeList()));
}

const limit = 1 << 24;
let caught;
try {
	(function() {}).apply(null, {
		length: limit,
		get 0() { throw "boom"; },
	});
} catch (e) {
	caught = e;
}
assert.sameValue(caught, "boom");

for (const length of [limit + 1, 2 ** 40]) {
	checkGetter(() => ({
		length,
		get 0() { throw new TypeError(); },
	}));
}

const descriptor = {
	get() { throw new TypeError(); },
	configurable: true,
};
checkGetter(() => Object.defineProperty(new Array(limit + 1), 0, descriptor));

// Use a fresh Array prototype even after a previous run installed the getter below.
const FreshArray = $262.createRealm().global.Array;
const holey = new FreshArray(limit + 1);
assert.throws(other.RangeError, () => crossApply(holey));
assert.throws(other.RangeError, () => crossReflectApply(holey));

Object.defineProperty(Array.prototype, 0, descriptor);
try {
	checkGetter(() => new Array(limit + 1));
} finally {
	delete Array.prototype[0];
}

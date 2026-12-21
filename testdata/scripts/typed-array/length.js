// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "length"
flags: [noStrict, noRepeat]
noRepeatReason: "it starts with the original length getter of typed arrays"
---*/

// The lengths read at warm sites follow the buffers and the properties: a fixed-length view
// that a shrinking leaves out of bounds, a view that tracks the length of its buffer, a detached
// buffer, a typed array with side data as the key of a WeakMap, one that gets an own length,
// and one of a class with a getter of its own.
class Sub extends Uint8Array {
	get length() { return 99; }
}
var rab = new ArrayBuffer(16, {maxByteLength: 32});
var fixed = new Int32Array(rab, 4, 2), tracking = new Int32Array(rab), detached = new Float64Array(2);
var key = new Uint16Array(3), own = new Uint8Array(2), sub = new Sub(2);
new WeakMap().set(key, 0);
function checkLengths(fixedLength, trackingLength, detachedLength, ownLength) {
	assert.sameValue(fixed.length, fixedLength);
	assert.sameValue(tracking.length, trackingLength);
	assert.sameValue(detached.length, detachedLength);
	assert.sameValue(key.length, 3);
	assert.sameValue(own.length, ownLength);
	assert.sameValue(sub.length, 99);
}
for (var i = 0; i < 3; i++) checkLengths(2, 4, 2, 2);
rab.resize(8);
detached.buffer.transfer();
Object.defineProperty(own, "length", {value: 5});
checkLengths(0, 2, 0, 5);
rab.resize(32);
checkLengths(2, 8, 0, 5);

// The length of a typed array keeps following its getter and own properties
// after repeated reads of the same site.
var a = new Uint8Array(4);
function len(x) { return x.length; }
for (var i = 0; i < 10; i++) len(a);
assert.sameValue(len(a), 4);
Object.defineProperty(Object.getPrototypeOf(Uint8Array.prototype), "length", {get() { return 7; }});
assert.sameValue(len(a), 7);
Object.defineProperty(a, "length", {value: 9});
assert.sameValue(len(a), 9);

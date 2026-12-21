// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "immutable element descriptors"
flags: [noStrict]
---*/

// The elements of an immutable buffer are non-writable and non-configurable,
// so a typed array on one can be frozen.
var ta = new Uint8Array(new ArrayBuffer(2).transferToImmutable());
var d = Object.getOwnPropertyDescriptor(ta, 0);
assert.sameValue(d.writable, false);
assert.sameValue(d.enumerable, true);
assert.sameValue(d.configurable, false);
assert.sameValue(Reflect.defineProperty(ta, 0, {value: 0}), true);
assert.sameValue(Reflect.defineProperty(ta, 0, {value: 1}), false);
assert.sameValue(Reflect.defineProperty(ta, 0, {value: "0"}), false);
assert.sameValue(Reflect.defineProperty(ta, 0, {writable: true}), false);
assert.sameValue(Reflect.defineProperty(ta, 0, {writable: false, enumerable: true, configurable: false}), true);
assert.sameValue(Object.isFrozen(ta), false);
assert.sameValue(Object.isFrozen(Object.freeze(ta)), true);
assert.throws(TypeError, () => Object.freeze(new Uint8Array(2)));

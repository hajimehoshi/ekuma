// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "immutable element store"
flags: [noStrict]
---*/

// A store into an immutable buffer fails before the value is converted,
// whether or not the index is valid and whatever the receiver is.
var ta = new Uint8Array(new Uint8Array([1, 2]).buffer.transferToImmutable()), calls = 0;
var v = {valueOf() { calls++; return 9; }};
for (var i = 0; i < 3; i++) { ta[0] = 7; ta[1] = v; }
assert.compareArray(ta, [1, 2]);
assert.sameValue(calls, 0);
var error;
try { (function() { "use strict"; ta[0] = 7; })(); } catch (e) { error = e; }
assert.sameValue(error instanceof TypeError, true);
assert.sameValue(Reflect.set(ta, 0, 1), false);
assert.sameValue(Reflect.set(ta, 5, 1), false);
assert.sameValue(Reflect.set(ta, "-0", 1), false);
assert.sameValue(Reflect.set(Object.create(ta), 0, 1), false);

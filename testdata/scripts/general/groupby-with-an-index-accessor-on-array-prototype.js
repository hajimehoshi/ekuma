// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "groupBy with an index accessor on Array.prototype"
flags: [noStrict, noRepeat]
noRepeatReason: "it adds an accessor to Array.prototype for good"
---*/

Object.defineProperty(Array.prototype, "0", { get() { throw 1; }, set(v) { throw 2; } });
var m = Map.groupBy(["a", "b"], () => "k");
var o = Object.groupBy(["a"], () => "k");
assert.sameValue(m.get("k").length, 2);
assert.sameValue(Object.getOwnPropertyDescriptor(m.get("k"), "1").value, "b");
assert.sameValue(o.k.length, 1);

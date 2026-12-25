// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Object.entries and Object.values give the properties of the target of Object.assign in the order of their creation"
---*/

const target = Object.assign({ a: 0, z: 9 }, { a: 1, b: 2, c: 3 });
assert.compareArray(Object.entries(target).flat(), ["a", 1, "z", 9, "b", 2, "c", 3]);
assert.compareArray(Object.values(target), [1, 9, 2, 3]);
assert.sameValue(Object.isSealed(Object.seal({ x: 1, y: 2 })), true);
assert.sameValue(Object.isFrozen(Object.freeze({ x: 1, y: 2 })), true);

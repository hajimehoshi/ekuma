// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Object.groupBy and Map.groupBy keep the order of the items in few large groups and in many small groups"
---*/

const items = [];
for (let i = 0; i < 30; i++) items.push(i);
const objGrouped = Object.groupBy(items, x => "k" + (x % 10));
assert.sameValue(Object.getPrototypeOf(objGrouped), null);
assert.sameValue(Object.keys(objGrouped).length, 10);
assert.compareArray(objGrouped.k0, [0, 10, 20]);
assert.compareArray(objGrouped.k9, [9, 19, 29]);
const objGroupedInTwo = Object.groupBy(items, x => x % 2 === 0 ? "even" : "odd");
assert.sameValue(objGroupedInTwo.even.length, 15);
assert.sameValue(objGroupedInTwo.odd.length, 15);
assert.sameValue(objGroupedInTwo.even[14], 28);

const mapGrouped = Map.groupBy(items, x => x % 10);
assert.sameValue(mapGrouped.size, 10);
assert.compareArray(mapGrouped.get(0), [0, 10, 20]);
assert.compareArray(mapGrouped.get(9), [9, 19, 29]);
const mapGroupedInTwo = Map.groupBy(items, x => x % 2);
assert.sameValue(mapGroupedInTwo.get(0).length, 15);
assert.sameValue(mapGroupedInTwo.get(1).length, 15);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: splice moves the elements of a long array of each kind and keeps their order
---*/

const n = 70000;

function firstDifference(actual, expected) {
  if (actual.length !== expected.length) {
    return `length ${actual.length}, want ${expected.length}`;
  }
  for (let i = 0; i < expected.length; i++) {
    if (actual[i] !== expected[i]) {
      return `index ${i}`;
    }
  }
  return "";
}

for (const make of [i => i, i => i + 0.5, i => "k" + i, i => i % 3 === 0 ? "k" + i : i]) {
  const array = [];
  for (let i = 0; i < n; i++) {
    array.push(make(i));
  }
  const many = array.map((_, i) => make(-i));
  // The items leave the length as it is, grow it and shrink it, by a little and by a lot.
  for (const [start, count, items] of [
    [1, 0, [make(-1)]],
    [2, 0, [make(-2), make(-3), make(-4)]],
    [1, 3, []],
    [3, 2, [make(-5), make(-6)]],
    [5, 1, many],
    [7, n, [make(-7)]],
    [0, 1, []],
  ]) {
    const expected = [];
    for (let i = 0; i < start; i++) {
      expected.push(array[i]);
    }
    for (const item of items) {
      expected.push(item);
    }
    for (let i = start + count; i < array.length; i++) {
      expected.push(array[i]);
    }
    const expectedRemoved = [];
    for (let i = start; i < start + count; i++) {
      expectedRemoved.push(array[i]);
    }
    const removed = array.splice(start, count, ...items);
    const label = `splice(${start}, ${count}, ${items.length} items) of ${typeof make(0)}`;
    assert.sameValue(firstDifference(removed, expectedRemoved), "", label);
    assert.sameValue(firstDifference(array, expected), "", label);
  }
}

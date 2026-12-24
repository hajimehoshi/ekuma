// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: unshift moves the elements of a long array of each kind and keeps their order
---*/

const n = 70000;
for (const make of [i => i, i => i + 0.5, i => "k" + i, i => i % 3 === 0 ? "k" + i : i]) {
  const array = [];
  for (let i = 0; i < n; i++) {
    array.push(make(i));
  }
  // The first call can move the elements to larger storage. The others move them in place.
  assert.sameValue(array.unshift(make(-1)), n + 1);
  assert.sameValue(array.unshift(make(-2)), n + 2);
  assert.sameValue(array.unshift(make(-5), make(-4), make(-3)), n + 5);
  let wrong = -1;
  for (let i = 0; i < n + 5; i++) {
    if (array[i] !== make(i - 5)) {
      wrong = i;
      break;
    }
  }
  assert.sameValue(wrong, -1);
}

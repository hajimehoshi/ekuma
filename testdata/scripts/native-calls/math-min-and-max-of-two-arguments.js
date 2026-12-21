// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Math.min and Math.max of two arguments, numbers or not, and other functions called the same way"
---*/

for (const [a, b, min, max] of [
  [1, 2, 1, 2],
  [2, 1, 1, 2],
  [0, -0, -0, 0],
  [-0, 0, -0, 0],
  [NaN, 1, NaN, NaN],
  [1, NaN, NaN, NaN],
  [-Infinity, Infinity, -Infinity, Infinity],
  [1.5, -2.5, -2.5, 1.5],
]) {
  assert.sameValue(Math.min(a, b), min);
  assert.sameValue(Math.max(a, b), max);
}

var log = [];
var three = {
  valueOf() { log.push("three"); return 3; },
};
var four = {
  valueOf() { log.push("four"); return 4; },
};
assert.sameValue(Math.min(three, four), 3);
assert.compareArray(log, ["three", "four"]);
assert.sameValue(Math.max("7", 5), 7);
assert.sameValue(Math.min(4, 2, 3), 2);
assert.sameValue(Math.max.call(null, 8, 6), 8);
assert.sameValue(Math.pow(2, 3), 8);

var original = Math.min;
Math.min = function (a, b) {
  return "replaced";
};
assert.sameValue(Math.min(1, 2), "replaced");
Math.min = original;

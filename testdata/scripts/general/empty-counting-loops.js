// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "A loop with an empty body leaves its counter at the first value that fails the comparison"
---*/

function lt(i, n) { for (; i < n; i++) {} return i; }
function le(i, n) { for (; i <= n; ++i) {} return i; }
function gt(i, n) { for (; i > n; i--) {} return i; }
function ge(i, n) { for (; i >= n; --i) {} return i; }
function away(i, n) { for (; i < n; i--) { if (i < -5000) { break; } } return i; }

// Lengths around the number of iterations that may run between two polls.
[0, 1, 2, 1023, 1024, 1025, 1026, 2047, 2048, 2049, 2050, 5000].forEach(function (n) {
  assert.sameValue(lt(0, n), n);
  assert.sameValue(le(0, n), n + 1);
  assert.sameValue(gt(n, 0), 0);
  assert.sameValue(ge(n, 0), -1);
});

// Fractions, NaN, infinities and values that need a conversion.
assert.sameValue(lt(0.5, 3000), 3000.5);
assert.sameValue(gt(3000.25, -0.5), -0.75);
assert.sameValue(lt(0, NaN), 0);
assert.sameValue(lt(NaN, 5), NaN);
assert.sameValue(lt(-0, 0), -0);
assert.sameValue(le(-0, 0), 1);
assert.sameValue(gt(Infinity, Infinity), Infinity);
assert.sameValue(lt(0, "3000"), 3000);
assert.sameValue(lt("0", 3000), 3000);
assert.sameValue(lt(0, 3000n), 3000);
assert.sameValue(lt(0n, 3000), 3000n);
assert.sameValue(lt(undefined, 5), undefined);
assert.sameValue(away(0, 1), -5001);

// Literal limits.
var i;
function literals() {
  var a, b, c, d, e;
  for (a = 0; a < 3000; a++);
  for (b = 0; b <= 3000; b++);
  for (c = 3000; c > -3; c--);
  for (d = 3000; d >= -3; d--);
  e = 0;
  do { e++; } while (e < 3000);
  return [a, b, c, d, e];
}
assert.compareArray(literals(), [3000, 3001, -3, -4, 3000]);
assert.compareArray(literals(), [3000, 3001, -3, -4, 3000]);

// A counter that is its own limit, and a counter that a closure captures.
function own(i) { for (; i < i; i++) {} return i; }
assert.sameValue(own(3), 3);
function captured(n) {
  var i = 0;
  function get() { return i; }
  for (; i < n; i++) {}
  return get();
}
assert.sameValue(captured(3000), 3000);

// A global counter.
for (i = 0; i < 3000; i++) {}
assert.sameValue(i, 3000);

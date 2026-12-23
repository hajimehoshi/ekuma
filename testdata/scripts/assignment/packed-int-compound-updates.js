// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Compound index updates on packed int32 and boxed arrays preserve int32 widening, -0, non-numeric RHS, and post-increment results"
---*/

function addVar(a, i, v) { return a[i] += v; }
function subVar(a, i, v) { return a[i] -= v; }
function addLit(a, i) { return a[i] += 3; }
function subLit(a, i) { return a[i] -= 2; }
function postIncVar(a, i) { return a[i]++; }
function preDecVar(a, i) { return --a[i]; }
function postIncLit(a) { return a[1]++; }
function addIntLit(a, v) { return a[1] += v; }

// Warm up packed int32 paths.
for (var k = 0; k < 6; k++) {
  var p = [1, 10, 20];
  assert.sameValue(addVar(p, 1, 5), 15);
  assert.sameValue(subVar(p, 1, 3), 12);
  assert.sameValue(addLit(p, 1), 15);
  assert.sameValue(subLit(p, 1), 13);
  assert.sameValue(postIncVar(p, 1), 13);
  assert.sameValue(p[1], 14);
  assert.sameValue(preDecVar(p, 1), 13);
  assert.sameValue(postIncLit(p), 13);
  assert.sameValue(p[1], 14);
  assert.sameValue(addIntLit(p, 6), 20);
  assert.sameValue(p[1], 20);
}

// Int32 overflow widens cleanly to float64.
var hi = [0, 2147483647];
assert.sameValue(postIncVar(hi, 1), 2147483647);
assert.sameValue(hi[1], 2147483648);
var lo = [0, -2147483648];
assert.sameValue(preDecVar(lo, 1), -2147483649);
assert.sameValue(lo[1], -2147483649);
var hiLit = [0, 2147483646];
assert.sameValue(addIntLit(hiLit, 5), 2147483651);
assert.sameValue(hiLit[1], 2147483651);

// Fractional widening and -0 preservation.
var frac = [1, 2, 3];
assert.sameValue(addVar(frac, 1, 0.5), 2.5);
assert.sameValue(frac[1], 2.5);
var z = [0, 0];
assert.sameValue(addVar(z, 1, -0), 0);
assert.sameValue(Object.is(z[1], 0), true);
z[1] = -0;
assert.sameValue(Object.is(addVar(z, 1, -0), -0), true);
assert.sameValue(Object.is(z[1], -0), true);

// Non-numeric RHS on packed int32 arrays.
var s = [1, 2, 3];
assert.sameValue(addVar(s, 1, "x"), "2x");
assert.sameValue(s[1], "2x");
var s2 = [1, 7, 3];
assert.sameValue(subVar(s2, 1, "2"), 5);
assert.sameValue(s2[1], 5);

// Boxed array variable-index compound updates, including shared elements and holes.
for (var k = 0; k < 4; k++) {
  var b = [{}, 10, "tag"];
  assert.sameValue(addVar(b, 1, 4), 14);
  assert.sameValue(postIncVar(b, 1), 14);
  assert.sameValue(b[1], 15);
  assert.sameValue(subVar(b, 1, 5), 10);
}
var orig = [{}, 1, 2];
var copy = orig.slice();
assert.sameValue(addVar(copy, 1, 9), 10);
assert.sameValue(orig[1], 1);
assert.sameValue(copy[1], 10);
var holey = [{}, , 1];
assert.sameValue(addVar(holey, 1, 1), NaN);

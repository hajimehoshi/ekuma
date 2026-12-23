// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Updates of an element with a literal index in a warmed-up function follow the kind of each element and operand"
---*/

function add(a, v) { return a[1] += v; }
function subtract(a, v) { return a[1] -= v; }
function addLiteral(a) { return a[1] += 3; }
function subtractLiteral(a) { return a[1] -= 3; }
function increment(a) { return ++a[1]; }
function decrement(a) { return --a[1]; }

function updates(make) {
  for (var k = 0; k < 4; k++) {
    var a = make();
    assert.sameValue(add(a, 0.5), 10.5);
    assert.sameValue(subtract(a, 2), 8.5);
    assert.sameValue(addLiteral(a), 11.5);
    assert.sameValue(subtractLiteral(a), 8.5);
    assert.sameValue(increment(a), 9.5);
    assert.sameValue(decrement(a), 8.5);
    assert.sameValue(a[1], 8.5);
  }
}
updates(function () { return [1, 10, 3]; });
updates(function () { return [1, 10, "boxed"]; });
updates(function () { return new Float64Array([1, 10, 3]); });

// Operands that are not numbers.
var a = [{}, 1, 2];
assert.sameValue(add(a, "x"), "1x");
assert.sameValue(add(a, 1), "1x1");
assert.sameValue(subtract(a, 1), NaN);
a[1] = "7";
assert.sameValue(subtract(a, "2"), 5);

// The sign of a zero.
a[1] = -0;
assert.sameValue(add(a, -0), -0);
assert.sameValue(subtract(a, 0), -0);
assert.sameValue(add(a, 0), 0);

// A hole, and an array that shares its elements with a copy.
var holey = [{}, , 1];
assert.sameValue(add(holey, 1), NaN);
var original = [{}, 1, 2];
var copied = original.slice();
assert.sameValue(add(copied, 1), 2);
assert.sameValue(original[1], 1);
assert.sameValue(add(original, 5), 6);
assert.sameValue(copied[1], 2);

var frozen = Object.freeze([{}, 1]);
try { add(frozen, 1); } catch (e) { assert.sameValue(e.constructor, TypeError); }
assert.sameValue(frozen[1], 1);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Same-property compound updates reuse a single verified writable cache while preserving post-increment values, accessors, non-writable properties, and prototype shadowing"
---*/

var strict = (function () { return this === undefined; })();

function addSame(o, v) { return o.x += v; }
function postIncExpr(o) { return o.x++ * 10 + o.x; }
function preIncSame(o) { return ++o.x; }
function addDiff(o, v) { return o.y = o.x + v; }

// Warm up both numeric-slot and boxed-slot objects.
function warm(make) {
  for (var k = 0; k < 6; k++) {
    var o = make();
    assert.sameValue(addSame(o, 3), 4);
    assert.sameValue(postIncExpr(o), 45);
    assert.sameValue(o.x, 5);
    assert.sameValue(preIncSame(o), 6);
    assert.sameValue(addDiff(o, 2), 8);
    assert.sameValue(o.x, 6);
    assert.sameValue(o.y, 8);
  }
}
warm(function () { return {x: 1, y: 0}; });
warm(function () { return {tag: "boxed", x: 1, y: 0}; });

// Post-increment keeps old value even when updated in place.
var p = {x: 7};
var old = p.x++;
assert.sameValue(old, 7);
assert.sameValue(p.x, 8);

// Non-writable own property must not be updated via the fast path.
var ro = Object.defineProperty({y: 0}, "x", {value: 10, writable: false});
for (var k = 0; k < 4; k++) {
  if (strict) {
    assert.throws(TypeError, function () { addSame(ro, 1); });
    assert.throws(TypeError, function () { postIncExpr(ro); });
  } else {
    addSame(ro, 1);
    assert.sameValue(postIncExpr(ro), 110);
  }
  assert.sameValue(ro.x, 10);
}

// Prototype property is read from prototype and written as own property.
var proto = {x: 20};
var child = Object.create(proto);
assert.sameValue(postIncExpr(child), 221);
assert.sameValue(proto.x, 20);
assert.sameValue(child.x, 21);

// Accessor property invokes both getter and setter.
var calls = [];
var acc = {
  get x() { calls.push("g"); return 3; },
  set x(v) { calls.push("s:" + v); }
};
assert.sameValue(postIncExpr(acc), 33);
assert.compareArray(calls, ["g", "s:4", "g"]);

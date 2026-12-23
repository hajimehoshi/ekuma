// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Updates of one property in a warmed-up function follow the attributes, the shape and the value of the object of each call"
---*/

var strict = (function () { return this === undefined; })();

function add(o, v) { return o.n += v; }
function increment(o) { return ++o.n; }
function decrement(o) { return o.n--; }
function copy(o, v) { return o.m = o.n + v; }

function warm(make) {
  for (var k = 0; k < 4; k++) {
    var o = make();
    assert.sameValue(add(o, 2), 3);
    assert.sameValue(increment(o), 4);
    assert.sameValue(decrement(o), 4);
    assert.sameValue(o.n, 3);
    assert.sameValue(copy(o, 4), 7);
    assert.sameValue(o.n, 3);
    assert.sameValue(o.m, 7);
  }
}
warm(function () { return {n: 1, m: 0}; });
warm(function () { return {s: "boxed", n: 1, m: 0}; });

// The value need not be a number.
var mixed = {s: "boxed", n: "a", m: 0};
assert.sameValue(add(mixed, 1), "a1");
assert.sameValue(mixed.n, "a1");
var numeric = {n: 1, m: 0};
assert.sameValue(add(numeric, "b"), "1b");
assert.sameValue(numeric.n, "1b");

// -0 and NaN.
var zero = {n: -0, m: 0};
assert.sameValue(add(zero, -0), -0);
assert.sameValue(zero.n, -0);
assert.sameValue(add(zero, NaN), NaN);
assert.sameValue(zero.n, NaN);

// A property that a read can use but a store cannot.
function refuses(o, update) {
  for (var k = 0; k < 4; k++) {
    if (strict) {
      assert.throws(TypeError, function () { update(o, 1); });
    } else {
      update(o, 1);
    }
    assert.sameValue(o.n, 5);
  }
}
[add, increment, decrement].forEach(function (update) {
  refuses(Object.defineProperty({m: 0}, "n", {value: 5}), update);
  refuses(Object.defineProperty({s: "boxed", m: 0}, "n", {value: 5}), update);
  refuses(Object.freeze({n: 5, m: 0}), update);
  refuses(Object.freeze({s: "boxed", n: 5, m: 0}), update);
});

// An update of an inherited property creates an own one.
var proto = {n: 1};
var child = Object.create(proto);
assert.sameValue(add(child, 1), 2);
assert.sameValue(proto.n, 1);
assert.sameValue(add(child, 1), 3);
assert.sameValue(proto.n, 1);
assert.sameValue(child.n, 3);

// An accessor.
var log = [];
var accessor = {get n() { log.push("get"); return 1; }, set n(v) { log.push("set " + v); }};
assert.sameValue(add(accessor, 1), 2);
assert.sameValue(increment(accessor), 2);
assert.compareArray(log, ["get", "set 2", "get", "set 2"]);

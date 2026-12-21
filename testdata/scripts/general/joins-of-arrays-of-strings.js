// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "joins of arrays of strings, and of the arrays and separators that need the full algorithm"
---*/

var short = ["a", "bc", "def"];
var long = ["a string longer than eight bytes", "another one"];
assert.sameValue(short.join(""), "abcdef");
assert.sameValue(short.join(), "a,bc,def");
assert.sameValue(short.join(" | "), "a | bc | def");
assert.sameValue(long.join("+"), "a string longer than eight bytes+another one");
assert.sameValue([].join("x"), "");
assert.sameValue(["only"].join("x"), "only");

// Joins longer than eight bytes with characters outside ASCII.
var r = ["abcdef", "ghijkl"].join("é"), u = ["ébcdef", "ghijkl"].join(",");
assert.sameValue(r.length, 13);
assert.sameValue(r.charCodeAt(6), 233);
assert.sameValue(u.length, 13);
assert.sameValue(u[12], "l");

// Arrays with holes, a length past their elements, and elements of other types.
var holes = ["a", , "c"], longer = ["a"];
longer.length = 1000;
assert.sameValue(holes.join("-"), "a--c");
assert.sameValue(longer.join("-").length, 1000);
assert.sameValue(["a", 1, null, "b"].join("-"), "a-1--b");

// A join of an array that a join of the same array reaches is empty, even of strings only.
var cyc = ["a"];
cyc.push({
  toString() {
    cyc[1] = "b";
    return cyc.join("+");
  },
});
assert.sameValue(cyc.join("-"), "a-");

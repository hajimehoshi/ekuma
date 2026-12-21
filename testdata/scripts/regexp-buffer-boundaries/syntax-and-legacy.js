// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "buffer boundary escapes preserve legacy non-Unicode behavior and enforce u/v class and quantifier syntax restrictions"
---*/

// Legacy non-Unicode mode: \A, \z, \Z are identity escapes (quantifiable and allowed in classes).
assert.sameValue(/\A+/.exec("AA")[0], "AA");
assert.sameValue(/\z+/.exec("zz")[0], "zz");
assert.sameValue(/\Z+/.exec("ZZ")[0], "ZZ");
assert.sameValue(/\A/m.exec("xA").index, 1);
assert.sameValue(/\z/m.exec("xz").index, 1);
assert.sameValue(/\Z/m.exec("xZ").index, 1);
assert.sameValue(/[\A\z\Z]+/.exec("AzZ")[0], "AzZ");

// Unicode modes (u and v): invalid inside character classes and string disjunctions.
var classPatterns = ["[\\A]", "[\\z]", "[\\Z]"];
for (var i = 0; i < classPatterns.length; i++) {
  var pat = classPatterns[i];
  assert.throws(SyntaxError, function () {
    new RegExp(pat, "u");
  });
  assert.throws(SyntaxError, function () {
    new RegExp(pat, "v");
  });
  assert.throws(SyntaxError, function () {
    eval("/" + pat + "/u");
  });
  assert.throws(SyntaxError, function () {
    eval("/" + pat + "/v");
  });
}

assert.throws(SyntaxError, function () {
  new RegExp("[\\q{\\A}]", "v");
});
assert.throws(SyntaxError, function () {
  new RegExp("[\\q{\\z}]", "v");
});
assert.throws(SyntaxError, function () {
  new RegExp("[\\q{\\Z}]", "v");
});

// Unicode modes (u and v): literal quantifier early SyntaxErrors.
var quantified = ["\\A*", "\\z+", "\\Z?", "\\A{1}", "\\z{1,}", "\\Z{1,2}?"];
for (var i = 0; i < quantified.length; i++) {
  var q = quantified[i];
  assert.throws(SyntaxError, function () {
    eval("/" + q + "/u");
  });
  assert.throws(SyntaxError, function () {
    eval("/" + q + "/v");
  });
}

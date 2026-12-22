// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "non-ASCII-only subexpressions are pruned on ASCII subjects without breaking non-ASCII or /iu folding"
---*/

var ascii = "This is an ASCII string with x and foo that could take forever";

// Whole-pattern non-ASCII pruning (including backtracking prefixes).
assert.sameValue(ascii.match(/(((.*)*)*x)\u0100/), null);
assert.sameValue(ascii.match(/(((.*)*)*x)[\u0107\u0103\u0100]/), null);
assert.sameValue(ascii.match(/(((.*)*)*x)[^\x00-\xff]/), null);
assert.sameValue(ascii.match(/(?=(((.*)*)*x)\u0100)foo/), null);
assert.sameValue(ascii.match(/(((.*)*)*x)\u0100{2,}/), null);

// Partial pruning: ASCII-feasible branches and lookarounds still match.
assert.compareArray(/(a|(((.*)*)*x)\u0103|(((.*)*)*x)\u0100)/.exec(ascii), [
  "a", "a", undefined, undefined, undefined, undefined, undefined, undefined
]);
assert.compareArray(/(?!(((.*)*)*x)\u0100)foo/.exec(ascii), [
  "foo", undefined, undefined, undefined
]);
assert.compareArray(/(?:(((.*)*)*x)\u0100)*foo/.exec(ascii), [
  "foo", undefined, undefined, undefined
]);

// Zero-minimum quantifiers over non-ASCII still match empty on ASCII.
assert.sameValue(/\u0100?/.test("abcd"), true);
assert.sameValue("prune".match(/\u00e5{1,1}prune/), null);
assert.compareArray("prune".match(/\u00e5{0,0}prune/), ["prune"]);

// Non-ASCII subjects must still execute the non-ASCII branches.
assert.compareArray(/(a|b\u0103|c\u0100)/.exec("zzc\u0100"), ["c\u0100", "c\u0100"]);
assert.sameValue(/(?!x\u0100)x\u0100/.exec("x\u0100"), null);

// Unicode /iu and /iv case folding: U+017F (long s) and U+212A (Kelvin) match ASCII.
assert.compareArray(/\u017F/iu.exec("s"), ["s"]);
assert.compareArray(/\u212A/iu.exec("k"), ["k"]);
assert.compareArray(/(z|\u017F+)/iv.exec("SS"), ["SS", "SS"]);
assert.sameValue(/\u017F/i.exec("s"), null);
assert.sameValue(/\u212A/i.exec("k"), null);

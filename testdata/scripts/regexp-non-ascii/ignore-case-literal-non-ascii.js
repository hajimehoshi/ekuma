// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "case-insensitive literal RegExp matching on non-ASCII subjects preserves Unicode folding semantics and stays linear"
---*/

// /i literal on a non-ASCII subject (no k/s) uses foldPrefix/foldWhole fast path.
const nonASCII = "é" + "a".repeat(20000) + "b";
const longPat = "a".repeat(5000) + "b";
const m1 = new RegExp(longPat, "i").exec(nonASCII);
assert.sameValue(m1 !== null, true);
assert.sameValue(m1.index, 15001);
assert.sameValue(m1[0].length, 5001);

// Non-matching long /i literal on a non-ASCII subject.
assert.sameValue(new RegExp("a".repeat(5000) + "c", "i").exec(nonASCII), null);

// /i literal with prefix + non-literal suffix on a non-ASCII subject (UTF-16 indices across surrogate pair).
const m2 = /abcdef\d/i.exec("😀éAbCdEf7z");
assert.sameValue(m2 !== null, true);
assert.sameValue(m2.index, 3);
assert.sameValue(m2[0], "AbCdEf7");

// /iu and /iv without k/s still match ASCII letters on non-ASCII subjects.
for (const flags of ["iu", "iv"]) {
  const m = new RegExp("abcdef", flags).exec("😀éAbCdEf");
  assert.sameValue(m !== null, true, flags);
  assert.sameValue(m.index, 3, flags);
  assert.sameValue(m[0], "AbCdEf", flags);
}

// /iu and /iv WITH k/s must still match U+212A (Kelvin) and U+017F (long s).
for (const flags of ["iu", "iv"]) {
  const mk = new RegExp("abcKdef", flags).exec("éabc\u212Adef");
  assert.sameValue(mk !== null, true, flags + " Kelvin");
  assert.sameValue(mk.index, 1, flags + " Kelvin");
  assert.sameValue(mk[0], "abc\u212Adef", flags + " Kelvin");

  const ms = new RegExp("abcSdef", flags).exec("éabc\u017Fdef");
  assert.sameValue(ms !== null, true, flags + " long s");
  assert.sameValue(ms.index, 1, flags + " long s");
  assert.sameValue(ms[0], "abc\u017Fdef", flags + " long s");
}

// /i without u/v must NOT fold k/s to U+212A/U+017F, and must match ASCII k/s after non-ASCII.
assert.sameValue(/abckdef/i.exec("éabc\u212Adef"), null);
assert.sameValue(/abcsdef/i.exec("éabc\u017Fdef"), null);
const mks = /abcksdef/i.exec("éAbCKsDeF");
assert.sameValue(mks !== null, true);
assert.sameValue(mks.index, 1);
assert.sameValue(mks[0], "AbCKsDeF");

// Lookbehind foldRun remaining-length guard on short non-ASCII subjects.
assert.sameValue(/(?<=abcdef)x/i.exec("éx"), null);
assert.sameValue(/(?<=abcdef)x/i.exec("éAbCdEfx")[0], "x");

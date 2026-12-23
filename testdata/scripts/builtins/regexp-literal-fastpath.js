/*---
description: RegExp whole-literal exec, test, and replace fast paths across ASCII, non-ASCII, hasIndices, and 256-byte buffer boundaries
---*/

// hasIndices (d flag) must not take the plain literal match result fast path.
var dMatch = /abc/d.exec("xxabcxx");
assert.sameValue(dMatch[0], "abc");
assert.sameValue(dMatch.index, 2);
assert.compareArray(dMatch.indices[0], [2, 5]);

// Non-ASCII whole-literal exec/test at index 0 and > 0, stateless and stateful.
var utf16Sub = "the quick brown \u1da0\u1d52\u02e3 jumped over the lazy \u1d48\u1d52\u1d4d";
var m0 = /the quick brown \u1da0\u1d52\u02e3/.exec(utf16Sub);
assert.sameValue(m0[0], "the quick brown \u1da0\u1d52\u02e3");
assert.sameValue(m0.index, 0);
assert.sameValue(RegExp.lastMatch, "the quick brown \u1da0\u1d52\u02e3");
assert.sameValue(RegExp.leftContext, "");

var m1 = /\u1d48\u1d52\u1d4d/.exec(utf16Sub);
assert.sameValue(m1[0], "\u1d48\u1d52\u1d4d");
assert.sameValue(m1.index, utf16Sub.length - 3);
assert.sameValue(RegExp.lastMatch, "\u1d48\u1d52\u1d4d");

assert.sameValue(/the quick brown \u1da0\u1d52\u02e3/.test(utf16Sub), true);
assert.sameValue(/\u1d48\u1d52\u1d4d/.test(utf16Sub), true);
assert.sameValue(/missing \u1d48/.test(utf16Sub), false);

// Surrogate pair in non-ASCII whole-literal with global flag.
var pairSub = "\u{1F600}a\u{1F600}b";
var pairRe = /\u{1F600}/gu;
var pm1 = pairRe.exec(pairSub);
assert.sameValue(pm1.index, 0);
assert.sameValue(pairRe.lastIndex, 2);
var pm2 = pairRe.exec(pairSub);
assert.sameValue(pm2.index, 3);
assert.sameValue(pairRe.lastIndex, 5);
assert.sameValue(pairRe.exec(pairSub), null);
assert.sameValue(pairRe.lastIndex, 0);

// Global literal replace: stack buffer (<= 256 bytes), exact 256 bytes, mid-loop spill, and tail spill.
assert.sameValue("the quick abc brown fox jumped abc over the lazy dog".replace(/abc /g, "-"),
  "the quick -brown fox jumped -over the lazy dog");
assert.sameValue(RegExp.lastMatch, "abc ");

// Exact 256-byte output from multiple replacements.
var exact256 = ("a".repeat(60) + "XX" + "b".repeat(60) + "XX" + "c".repeat(132)).replace(/XX/g, "YY");
assert.sameValue(exact256.length, 256);
assert.sameValue(exact256, "a".repeat(60) + "YY" + "b".repeat(60) + "YY" + "c".repeat(132));

// Tail spill: matches fit in 256 bytes, but appending the trailing tail exceeds 256 bytes.
var tailSpill = ("a".repeat(10) + "XX" + "b".repeat(10) + "XX" + "c".repeat(250)).replace(/XX/g, "Y");
assert.sameValue(tailSpill.length, 272);
assert.sameValue(tailSpill, "a".repeat(10) + "Y" + "b".repeat(10) + "Y" + "c".repeat(250));

// Mid-loop spill: multiple matches exceed 256 bytes during the loop.
var loopSpill = "XX".repeat(150).replace(/XX/g, "YYY");
assert.sameValue(loopSpill.length, 450);
assert.sameValue(loopSpill, "YYY".repeat(150));

// Prefix alone > 256 bytes before first match.
var bigPrefix = ("p".repeat(260) + "XX" + "q".repeat(10) + "XX" + "r").replace(/XX/g, "Z");
assert.sameValue(bigPrefix, "p".repeat(260) + "Z" + "q".repeat(10) + "Z" + "r");

// Single-match replaceOnce <= 256 and > 256 bytes.
assert.sameValue(("a".repeat(100) + "XX" + "b".repeat(100)).replace(/XX/, "YYY"),
  "a".repeat(100) + "YYY" + "b".repeat(100));
assert.sameValue(("a".repeat(150) + "XX" + "b".repeat(150)).replace(/XX/, "YYY"),
  "a".repeat(150) + "YYY" + "b".repeat(150));

// Sticky global literal replace.
assert.sameValue("abcabcXabc".replace(/abc/gy, "-"), "--Xabc");
assert.sameValue(RegExp.lastMatch, "abc");

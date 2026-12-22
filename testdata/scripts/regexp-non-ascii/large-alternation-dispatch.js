// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "large alternations dispatch accurately and preserve branch priority, captures, and flags"
---*/

// Large alternation with shared first characters (crbug-482998 shape).
function checkLargeAlt(flags) {
  var src = "(?:";
  for (var i = 128; i < 0x1000; i++) {
    src += String.fromCharCode(96 + i % 26) + String.fromCharCode(i) + "|";
  }
  src += "aa)";
  var re = new RegExp(src, flags);
  var noMatch = "zzzzzzz" + String.fromCharCode(3000) + "xxxxxxx".repeat(200);
  for (var j = 0; j < 20; j++) {
    assert.sameValue(re.test(noMatch), false);
  }
  assert.sameValue(re.exec("zzzaa")[0], "aa");
  var hit = String.fromCharCode(96 + 200 % 26) + String.fromCharCode(200);
  assert.sameValue(re.exec("zzz" + hit)[0], hit);
  if (flags === "i") {
    assert.sameValue(re.exec("zzzAA")[0], "AA");
  } else {
    assert.sameValue(re.exec("zzzAA"), null);
  }
}
checkLargeAlt("i");
checkLargeAlt("");

// Leftmost-first priority and captures in a dispatched (>=8 branches) alternation.
var prio = /^(?:a(b)|a(bc)|b1|c1|d1|e1|f1|g1|h1)/;
var m = prio.exec("abc");
assert.compareArray(m, ["ab", "b", undefined]);

// Case-insensitive shared prefix with captures and modifier groups.
var foldPrio = /^(?:a(1)|A(12)|b1|c1|d1|e1|f1|g1|h1)/i;
m = foldPrio.exec("A12");
assert.compareArray(m, ["A1", "1", undefined]);

// Unicode (/u) and UnicodeSets (/v) case folding with non-ASCII -> ASCII equivalents.
var uniAlt = /^(?:\u017F1|\u212A2|c3|d4|e5|f6|g7|h8)/iu;
assert.sameValue(uniAlt.exec("s1")[0], "s1");
assert.sameValue(uniAlt.exec("K2")[0], "K2");
assert.sameValue(uniAlt.exec("z9"), null);

var vAlt = /^(?:\u017F1|\u212A2|c3|d4|e5|f6|g7|h8)/iv;
assert.sameValue(vAlt.exec("S1")[0], "S1");
assert.sameValue(vAlt.exec("k2")[0], "k2");

// Non-Unicode surrogate pair splitting in a dispatched alternation.
var surrAlt = /(?:\uD83D\uDE00|\uD83D\uDE01|\uDE00z|a1|b1|c1|d1|e1|f1)/;
assert.sameValue(surrAlt.exec("xx\uD83D\uDE01yy")[0], "\uD83D\uDE01");
assert.sameValue(surrAlt.exec("xx\uD83D\uDE00zyy")[0], "\uD83D\uDE00");
assert.sameValue(surrAlt.exec("xx\uD83D\uDE02\uDE00zyy")[0], "\uDE00z");

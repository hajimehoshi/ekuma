// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "v-flag character classes combining empty escapes with \\q{...} round-trip consistently through eval near MaxRegExpNodes"
flags: [onlyStrict, noRepeat]
noRepeatReason: "each evaluation builds RegExp patterns at the MaxRegExpNodes boundary"
---*/

// Basic matching and round-trip for empty /v escapes combined with \q{...}.
for (const pat of ["[\\P{Any}\\q{ab}]", "[\\p{sc=Hrkt}\\q{ab|cd}]"]) {
  const re = new RegExp(pat, "v");
  assert.sameValue(re.test("ab"), true, pat);
  assert.sameValue(re.test("z"), false, pat);
  const rt = eval("/" + re.source + "/" + re.flags);
  assert.sameValue(rt.test("ab"), true, pat + " roundtrip");
  assert.sameValue(rt.test("z"), false, pat + " roundtrip");
}

// Check the MaxRegExpNodes boundary (500_000 on native -> 249_995 (?:) pads;
// 250_000 on wasm -> 124_995 (?:) pads) for both \P{Any} and \p{sc=Hrkt}.
// Each (?:) charges 2 nodes and 0 insts, "a" charges 1 node, the top-level
// sequence charges 1 node, and each empty-escape class charges 4 nodes
// (2*padCount + 10 total).
const units = "[\\P{Any}\\q{ab}][\\p{sc=Hrkt}\\q{ab}]";
let pad = "(?:)".repeat(249995) + "a";
let maxRe;
try {
  maxRe = new RegExp(pad + units, "v");
} catch (e) {
  assert.sameValue(e instanceof SyntaxError, true);
  pad = "(?:)".repeat(124995) + "a";
  maxRe = new RegExp(pad + units, "v");
}

const maxRt = eval("/" + maxRe.source + "/" + maxRe.flags);
assert.sameValue(maxRt.source, maxRe.source);
assert.throws(SyntaxError, function () {
  new RegExp(pad + units + "b", "v");
});
assert.throws(SyntaxError, function () {
  eval("if (false) /" + pad + units + "b/v");
});

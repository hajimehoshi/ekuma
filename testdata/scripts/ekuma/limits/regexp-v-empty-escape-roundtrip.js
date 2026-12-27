// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "v-flag character classes combining empty escapes with \\q{...} round-trip consistently through eval near MaxRegExpNodes"
flags: [onlyStrict]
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

// Check the MaxRegExpNodes boundary (500_000 on native -> 124_999 units;
// 250_000 on wasm -> 62_499 units) for both \P{Any} and \p{sc=Hrkt}.
const unit = "[\\P{Any}\\q{ab}]";
let maxUnits = 124999;
let maxRe;
try {
  maxRe = new RegExp(unit.repeat(maxUnits), "v");
} catch (e) {
  assert.sameValue(e instanceof SyntaxError, true);
  maxUnits = 62499;
  maxRe = new RegExp(unit.repeat(maxUnits), "v");
}

const maxRt = eval("/" + maxRe.source + "/" + maxRe.flags);
assert.sameValue(maxRt.source, maxRe.source);
assert.throws(SyntaxError, function () {
  eval("/" + unit.repeat(maxUnits + 1) + "/v");
});

const hrktUnit = "[\\p{sc=Hrkt}\\q{ab}]";
const hrktRe = new RegExp(hrktUnit.repeat(maxUnits), "v");
const hrktRt = eval("/" + hrktRe.source + "/" + hrktRe.flags);
assert.sameValue(hrktRt.source, hrktRe.source);
assert.throws(SyntaxError, function () {
  eval("/" + hrktUnit.repeat(maxUnits + 1) + "/v");
});

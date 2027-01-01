// v-flag RegExp literals (validated at parse time) and new RegExp (compiled at runtime)
// must make the same accept/reject decision for deduplicated, folded, intersected, and
// subtracted UnicodeSets character classes.

// Repeated \p{RGI_Emoji} in a union deduplicates to one set of strings, so both literal
// parsing and runtime compilation must accept it.
{
  const body = "[" + "\\p{RGI_Emoji}".repeat(120) + "]";
  const reLit = eval("/" + body + "/v");
  const reDyn = new RegExp(body, "v");
  assert.sameValue(reLit.test("\u{1F468}\u200D\u{1F469}\u200D\u{1F467}"), true);
  assert.sameValue(reDyn.test("\u{1F468}\u200D\u{1F469}\u200D\u{1F467}"), true);
}

// Disjoint intersection and self-subtraction eliminate strings in both validation and compilation.
{
  const body = "[" + "\\p{RGI_Emoji}--\\p{RGI_Emoji}" + "]";
  const reLit = eval("/" + body + "/v");
  const reDyn = new RegExp(body, "v");
  assert.sameValue(reLit.test("\u{1F468}\u200D\u{1F469}\u200D\u{1F467}"), false);
  assert.sameValue(reDyn.test("\u{1F468}\u200D\u{1F469}\u200D\u{1F467}"), false);
}

// Case-insensitive v-flag class string disjunction deduplicates folded strings identically.
{
  const reLit = /[\q{aa}\q{AA}]/vi;
  const reDyn = new RegExp("[\\q{aa}\\q{AA}]", "vi");
  assert.sameValue(reLit.test("Aa"), true);
  assert.sameValue(reDyn.test("Aa"), true);
}

// Empty \q{} class and disjoint intersection with \q{} work identically across literal and RegExp.
{
  assert.compareArray(/[\q{}]/v.exec(""), [""]);
  assert.sameValue(/[\q{}&&\q{aa}]/v.test(""), false);
  assert.sameValue(new RegExp("[\\q{}&&\\q{aa}]", "v").test(""), false);
}

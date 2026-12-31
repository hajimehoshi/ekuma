// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Intl.Collator uses collation-specific parent fallback without general ParentLocales overrides like hi-Latn -> en-IN"
---*/

// Hindi collation orders anusvara (U+0902) before candrabindu (U+0901), unlike en-IN.
assert.sameValue(new Intl.Collator("hi").compare("\u0902", "\u0901"), -1, "hi");
assert.sameValue(new Intl.Collator("hi-Latn").compare("\u0902", "\u0901"), -1, "hi-Latn");
assert.sameValue(new Intl.Collator("en-IN").compare("\u0902", "\u0901"), 1, "en-IN");

// Norwegian Bokmal (nb) and Nynorsk (nn) continue to inherit Norwegian (no) collation.
for (const tag of ["no", "nb", "nn"]) {
	assert.sameValue(new Intl.Collator(tag).compare("z", "\u00e6"), -1, tag + " z < ae");
}

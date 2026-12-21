// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Locale variants have a per-subtag length limit and a tag may contain many distinct variants"
---*/

assert.sameValue(new Intl.Locale("en", {variants: "12345678"}).variants, "12345678");
for (const variants of ["123456789", "a".repeat(1 << 20)]) {
	assert.throws(RangeError, () => new Intl.Locale("en", {variants}));
}

const subtags = ["en"];
for (let i = 0; i < 100000; i++) subtags.push("v" + i.toString(36).padStart(4, "0"));
const tag = subtags.join("-");
assert.sameValue(Intl.getCanonicalLocales(tag)[0].length, 600002);

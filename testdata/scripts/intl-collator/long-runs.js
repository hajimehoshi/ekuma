// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Collation respects locale, combining mark order and differences before a large suffix"
---*/

assert.sameValue("a".localeCompare("B"), -1);
assert.sameValue("ä".localeCompare("z", "sv"), 1);
assert.sameValue("a".localeCompare("á", "en", {sensitivity: "base"}), 0);

const below = "\u0316";
const acute = "\u0301";
const grave = "\u0300";
const x = "x".repeat(65500);
const collator = new Intl.Collator("en");
function check(a, b, expected) {
	assert.sameValue(a.localeCompare(b), expected);
	assert.sameValue(collator.compare(a, b), expected);
}
for (const n of [30, 31]) {
	check("e" + below.repeat(n) + acute, "é" + below.repeat(n), 0);
}
for (const n of [20, 2000]) {
	check("e" + (acute + below).repeat(n), "é" + below.repeat(n) + acute.repeat(n - 1), 0);
}
check("e" + (acute + below).repeat(2000), "é" + below.repeat(2000) + acute.repeat(1998), 1);
const expected = x + "é" + below.repeat(100) + acute.repeat(99);
check(x + "e" + (acute + below).repeat(100), expected, 0);
check(x + "e" + (grave + below).repeat(100), expected, 1);
const marks = below.repeat(30);
const accent = new Intl.Collator("en", {sensitivity: "accent"});
assert.sameValue(accent.compare("E" + marks + acute, "é" + marks), 0);
const ignore = new Intl.Collator("en", {ignorePunctuation: true});
assert.sameValue(ignore.compare("-e" + marks + acute, "é" + marks), 0);

const tail = "x".repeat(10 << 20);
const compare = new Intl.Collator("fr-CA", {numeric: true, ignorePunctuation: true}).compare;
assert.sameValue(compare("a" + tail, "b" + tail) < 0, true);

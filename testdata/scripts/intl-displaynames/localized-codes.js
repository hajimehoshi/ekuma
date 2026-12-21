// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Display names reflect language, style, dialect and fallback options"
---*/

const languages = new Intl.DisplayNames("en", {type: "language"});
assert.sameValue(languages.of("en-US"), "American English");
assert.sameValue(languages.of("zh-Hant-TW"), "Traditional Chinese (Taiwan)");
assert.sameValue(languages.of("en-Latn-US"), "American English (Latin)");
assert.sameValue(languages.of("de-1996"), "German (German orthography of 1996)");
assert.sameValue(languages.of("en-XY"), "en-XY");

const noFallback = new Intl.DisplayNames("en", {type: "language", fallback: "none"});
assert.sameValue(noFallback.of("en-XY"), undefined);
assert.sameValue(noFallback.of("hmn-PAHAWH3"), "Hmong (pahawh3)");
assert.sameValue(noFallback.of("hmn-unlisted"), undefined);

for (const [locale, options, code, expected] of [
	["en", {type: "language", style: "short"}, "en-GB", "UK English"],
	["en", {type: "language", languageDisplay: "standard"}, "en-US", "English (United States)"],
	["ja", {type: "language"}, "zh-Hans-SG", "簡体中国語 (シンガポール)"],
	["fr", {type: "region"}, "de", "Allemagne"],
	["en", {type: "region", style: "short"}, "GB", "UK"],
	["en", {type: "script"}, "hans", "Simplified"],
	["de", {type: "currency", style: "narrow"}, "usd", "US-Dollar"],
	["en", {type: "calendar"}, "islamic-civil", "Hijri Calendar (tabular, civil epoch)"],
	["en", {type: "dateTimeField", style: "short"}, "month", "mo."],
]) {
	assert.sameValue(new Intl.DisplayNames(locale, options).of(code), expected, code);
}

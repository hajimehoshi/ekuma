// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Locale case mappings preserve context across combining marks and chunk boundaries"
---*/

assert.sameValue("é".toUpperCase(), "É");
assert.sameValue("É".toLowerCase(), "é");
assert.sameValue("ß".toUpperCase(), "SS");
assert.sameValue("i".toLocaleUpperCase("tr"), "İ");
assert.sameValue("I".toLocaleLowerCase("az-Latn"), "ı");
assert.sameValue("i".toLocaleUpperCase("en"), "I");
assert.sameValue("i\u0307\u0301".toLocaleUpperCase("lt"), "I\u0301");
for (const language of ["tr", "el"]) {
	assert.sameValue("\u0345Σ".toLocaleLowerCase(language), "\u0345σ");
}
assert.sameValue("ὐ".toLocaleUpperCase("el"), "Υ");
assert.sameValue("α\u0301ί άι\u0301".toLocaleUpperCase("el"), "ΑΙ\u0308 ΑΪ");
assert.sameValue("η\u0301 η\u0301'α α'ή".toLocaleUpperCase("el"), "Η\u0301 Η'Α Α'Η");
assert.sameValue(("α" + "\u0301\u0308".repeat(2 ** 16)).toLocaleUpperCase("el"), "Α\u0308");

for (let n = 65528; n < 65544; n++) {
	const prefix = "a".repeat(n);
	for (const [language, text, upper] of [
		["tr", "İ", false], ["az", "İ", false], ["tr", "I\u0307", false],
		["lt", "i\u0307", true], ["lt", "I\u0307\u0300", false],
		["el", "ᾳ", true], ["el", "Α\u0301", true], ["el", "άι", true],
	]) {
		const map = s => upper ? s.toLocaleUpperCase(language) : s.toLocaleLowerCase(language);
		assert.sameValue(map(prefix + text).slice(n), map(text), language);
	}
}

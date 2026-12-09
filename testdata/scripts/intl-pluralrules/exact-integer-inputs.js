// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "select and selectRange convert inputs with ToNumber (rounding >53-bit strings and fractions past the precision of a Number and rejecting BigInts)"
---*/

function thrown(f) {
	try {
		f();
	} catch (e) {
		return e.constructor;
	}
	return undefined;
}

const plural = new Intl.PluralRules("ru");
const value = "100000000000000000021";
assert.sameValue(plural.select(value), "many");
let errName = "";
try {
	plural.select(BigInt(value));
} catch (e) {
	errName = e.name;
}
assert.sameValue(errName, "TypeError");
assert.sameValue(plural.select(Number(value)), "many");

const english = new Intl.PluralRules("en", {maximumFractionDigits: 20});
assert.sameValue(thrown(() => english.selectRange(1n, 2)), TypeError);
assert.sameValue(thrown(() => english.selectRange(1, 2n)), TypeError);
assert.sameValue(thrown(() => english.selectRange(1n, 2n)), TypeError);
assert.sameValue(english.select("1.00000000000000000001"), "one");
assert.sameValue(english.selectRange("1.00000000000000000001", "1.00000000000000000002"), "one");

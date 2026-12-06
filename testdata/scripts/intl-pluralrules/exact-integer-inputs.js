// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "plural selection converts inputs with ToNumber (rounding >53-bit strings and rejecting BigInts)"
---*/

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

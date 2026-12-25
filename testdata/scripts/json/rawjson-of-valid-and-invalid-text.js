// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "JSON.rawJSON accepts the text of a primitive without surrounding white space only"
---*/

for (const text of ["0", "-1.5e+2", "true", "false", "null", '"hello\\n\\u0041"']) {
	assert.sameValue(JSON.isRawJSON(JSON.rawJSON(text)), true, text);
}
for (const text of ["", " 1", "1 ", "{}", "[]", "1 2", "truefalse", "01", '"unterminated']) {
	assert.throws(SyntaxError, () => JSON.rawJSON(text), text);
}

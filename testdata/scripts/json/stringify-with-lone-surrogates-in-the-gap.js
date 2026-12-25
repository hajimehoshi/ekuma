// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "the copies of a gap that starts with a low surrogate and ends with a high one join into pairs at each level of the nesting"
---*/

const nested = { a: { b: [1, 2] }, c: 3 };
for (const gap of ["\uDC00\uD800", "\uDC00x\uD800"]) {
	const lines = ["{", gap + '"a": {', gap + gap + '"b": [', gap + gap + gap + "1,", gap + gap + gap + "2", gap + gap + "]", gap + "},", gap + '"c": 3', "}"];
	assert.sameValue(JSON.stringify(nested, null, gap), lines.join("\n"));
}

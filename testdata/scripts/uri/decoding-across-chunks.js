// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Decoding preserves surrogate pairs and multibyte characters across chunks"
---*/

for (const offset of [1, 2]) {
	const pad = "a".repeat(65536 - 6 - offset);
	const s = unescape(pad + "%uD800" + "\uDC00" + "z");
	assert.sameValue(s.length, pad.length + 3);
	assert.sameValue(s.codePointAt(pad.length), 0x10000);
	assert.sameValue(s.slice(pad.length), "𐀀z");
	assert.sameValue(encodeURIComponent(s.slice(pad.length)), "%F0%90%80%80z");
}
for (const offset of [1, 2, 3]) {
	const pad = "%20" + "a".repeat(65536 - 3 - offset);
	const s = decodeURI(pad + "𐀀z");
	assert.sameValue(s.codePointAt(s.length - 3), 0x10000);
	assert.sameValue(s.endsWith("𐀀z"), true);
	assert.sameValue(encodeURIComponent(s.slice(-3)), "%F0%90%80%80z");
}

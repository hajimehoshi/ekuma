// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "HTML string methods escape quotes after multibyte characters"
---*/

assert.sameValue("hi".anchor('a"b"c'), '<a name="a&quot;b&quot;c">hi</a>');
for (const [ch, size] of [["é", 2], ["あ", 3], ["😀", 4], ["\uD800", 3]]) {
	for (let i = 65536 - size + 1; i < 65536; i++) {
		const value = "a".repeat(i) + ch;
		assert.sameValue("x".link(value + '"'), '<a href="' + value + '&quot;">x</a>');
	}
}

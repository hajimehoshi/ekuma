// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a lone surrogate in the source joins an escaped surrogate into a pair"
flags: [noStrict]
---*/

assert.sameValue(eval("'\\uD83D" + "\uDE00'"), "\u{1F600}");
assert.sameValue(eval("'\uD83D" + "\\uDE00'"), "\u{1F600}");
assert.throws(SyntaxError, () => eval("var a\uD83D;"));

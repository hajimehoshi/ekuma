// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "string as UTF-16"
flags: [noStrict]
---*/

var s = "a\u{1F600}b";
assert.sameValue(s.length, 4);
assert.sameValue(s.charCodeAt(1), 55357);
assert.sameValue(s.charCodeAt(2), 56832);
assert.sameValue(s[3], "b");
assert.sameValue([...s].length, 3);
assert.sameValue(s.slice(1, 2).length, 1);

assert.sameValue(String.fromCharCode(65, 66, 0x3042), "ABあ");
assert.sameValue(String.fromCodePoint(65, 0x1f600), "A😀");

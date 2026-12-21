// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "string prefix and suffix at surrogate boundaries"
flags: [noStrict]
---*/

var s = "😀", h = "\ud83d", l = "\ude00";
assert.sameValue(s.startsWith(h), true);
assert.sameValue(s.startsWith(l, 1), true);
assert.sameValue(s.endsWith(l), true);
assert.sameValue(s.endsWith(h, 1), true);
assert.sameValue(s.startsWith(s, 1), false);
assert.sameValue(s.endsWith(s, 1), false);

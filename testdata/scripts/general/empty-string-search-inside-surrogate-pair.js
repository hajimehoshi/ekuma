// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "empty string search inside surrogate pair"
flags: [noStrict]
---*/

assert.sameValue("😀".indexOf("", 1), 1);
assert.sameValue("😀".lastIndexOf("", 1), 1);

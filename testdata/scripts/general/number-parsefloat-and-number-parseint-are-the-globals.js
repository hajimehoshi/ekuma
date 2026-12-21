// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Number.parseFloat and Number.parseInt are the globals"
flags: [noStrict]
---*/

assert.sameValue(Number.parseFloat === parseFloat, true);
assert.sameValue(Number.parseInt === parseInt, true);
assert.sameValue(Number.parseInt("ff", 16), 255);

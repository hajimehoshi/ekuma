// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "delete of an optional chain whose last link short-circuits"
flags: [noStrict]
---*/

var o = { a: undefined };
assert.sameValue(delete undefined?.x, true);
assert.sameValue(delete o.a?.["x"], true);
assert.sameValue(delete o?.a, true);

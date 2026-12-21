// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "optional chaining and nullish"
flags: [noStrict]
---*/

var o = { a: { b: 0 } };
assert.sameValue(o?.a?.b ?? "x", 0);
assert.sameValue(o.z?.b.c ?? "y", "y");
assert.sameValue(o.f?.(), undefined);

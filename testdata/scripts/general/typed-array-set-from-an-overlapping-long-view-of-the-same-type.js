// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "typed array set from an overlapping long view of the same type"
flags: [noStrict]
---*/

var a = new Uint8Array(70000);
for (var i = 0; i < a.length; i++) a[i] = i & 0xff;
a.set(a.subarray(0, 69999), 1);
assert.sameValue(a[0], 0);
assert.sameValue(a[1], 0);
assert.sameValue(a[65536], 255);
assert.sameValue(a[65537], 0);
assert.sameValue(a[69999], 110);

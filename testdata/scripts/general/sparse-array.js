// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "sparse array"
flags: [noStrict]
---*/

var a = []; a[5] = 1; a[100000] = 2;
assert.sameValue(a.length, 100001);
assert.sameValue(3 in a, false);
assert.sameValue(5 in a, true);
assert.sameValue(a[100000], 2);
assert.compareArray(Object.keys(a), ["5", "100000"]);

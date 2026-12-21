// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "objects left on shapes that a larger object passed through"
flags: [noStrict]
---*/

function make(n) { var o = {}; for (var i = 0; i < n; i++) o["q" + i] = i; return o; }
var a = make(12), b = make(11), c = make(10);
assert.sameValue(a.q11, 11);
assert.sameValue(b.q10, 10);
assert.sameValue(b.q11, undefined);
assert.sameValue(c.q9, 9);
assert.sameValue(c.q10, undefined);
assert.sameValue(c.q3, 3);
assert.sameValue(a.q0, 0);

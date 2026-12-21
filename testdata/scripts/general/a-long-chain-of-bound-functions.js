// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a long chain of bound functions"
flags: [noStrict]
---*/

var f = function g() {}, a = f.bind(null), b = a.bind(null), c = a.bind(null);
for (var i = 0; i < 200000; i++) f = f.bind(null);
assert.sameValue(f.name.length, 1200001);
assert.sameValue(f.name.slice(0, 12), "bound bound ");
assert.sameValue(f.name.slice(-7), "bound g");
assert.sameValue(a.name, "bound g");
assert.sameValue(b.name, "bound bound g");
assert.sameValue(c.name, "bound bound g");

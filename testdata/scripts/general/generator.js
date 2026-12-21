// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "generator"
flags: [noStrict]
---*/

function* g(n) { for (var i = 0; i < n; i++) { var x = yield i; if (x) i += x; } return "done"; }
var it = g(5);
assert.sameValue(it.next().value, 0);
assert.sameValue(it.next(2).value, 3);
assert.sameValue(it.next().value, 4);
assert.sameValue(it.next().value, "done");
assert.compareArray([...g(3)], [0, 1, 2]);

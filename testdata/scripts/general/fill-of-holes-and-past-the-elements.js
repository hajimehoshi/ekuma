// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "fill of holes and past the elements"
flags: [noStrict]
---*/

var a = [1, , 3]; a.length = 6; a.fill(0, 1, 5);
assert.compareArray(a, [1, 0, 0, 0, 0, undefined]);
assert.sameValue(5 in a, false);
assert.sameValue(new Array(3000).fill(2).lastIndexOf(2), 2999);

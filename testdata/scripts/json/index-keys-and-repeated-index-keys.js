// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "index keys and repeated index keys"
flags: [noStrict]
---*/

var o = JSON.parse('{"9999999":1,"1":2,"x":3,"0":4,"9999999":5,"1":6}');
assert.compareArray(Object.keys(o), ["0", "1", "9999999", "x"]);
assert.sameValue(o[0], 4);
assert.sameValue(o[1], 6);
assert.sameValue(o[9999999], 5);
assert.sameValue(o.x, 3);

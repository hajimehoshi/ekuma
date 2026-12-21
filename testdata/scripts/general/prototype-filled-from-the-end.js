// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "prototype filled from the end"
flags: [noStrict]
---*/

var p = {}; p[99] = 0; p.m = function () { return "m"; };
var o = Object.create(p);
function check(expected) {
	assert.sameValue(o.m(), "m");
	assert.sameValue(o[50], expected);
}
check(undefined);
for (var i = 98; i >= 0; i--) p[i] = i;
check(50);
check(50);

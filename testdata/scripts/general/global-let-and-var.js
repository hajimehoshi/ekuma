// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "global let and var"
flags: [noStrict]
---*/

let gl = 1;
var gv = 2;
function rd() {
	assert.sameValue(gl, 1);
	assert.sameValue(gv, 2);
	assert.sameValue(typeof nope, "undefined");
}
rd();
assert.sameValue("gv" in globalThis, true);
assert.sameValue("gl" in globalThis, false);

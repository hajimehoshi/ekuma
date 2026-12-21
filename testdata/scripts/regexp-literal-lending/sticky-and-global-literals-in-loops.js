// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "sticky and global literals in loops"
flags: [noStrict]
---*/

var seen = [];
var exec = RegExp.prototype.exec;
// patchExec makes the next call of exec record its RegExp object.
function patchExec() {
	RegExp.prototype.exec = function (s) { seen.push(this); RegExp.prototype.exec = exec; return exec.call(this, s); };
}
for (var i = 0; i < 3; i++) {
	assert.sameValue("aaa".replace(/a/y, "b"), "baa");
	assert.sameValue("aXaX".match(/X/g).length, 2);
	assert.sameValue("aXa".search(/a/y), 0);
	assert.sameValue("aXa".split(/a/y).length, 3);
}

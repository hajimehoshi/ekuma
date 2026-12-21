// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "other arguments converted by script code"
flags: [noStrict]
---*/

var seen = [];
function check(count) {
	assert.sameValue(new Set(seen).size, count);
	assert.sameValue(seen.every(function (r) { return r instanceof RegExp; }), true);
}
var exec = RegExp.prototype.exec;
// patchExec makes the next call of exec record its RegExp object.
function patchExec() {
	RegExp.prototype.exec = function (s) { seen.push(this); RegExp.prototype.exec = exec; return exec.call(this, s); };
}
var v = {toString() { patchExec(); return "x"; }, valueOf() { patchExec(); return 5; }};
for (var i = 0; i < 2; i++) {
	assert.sameValue("ab".replace(/b/g, v), "ax");
	assert.compareArray("a,b".split(/,/, v), ["a", "b"]);
}
check(4);

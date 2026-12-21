// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "callee that is not the String method"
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
function f(x) { return x.replace(/b/g, "x"); }
var o = {replace(re) { return re; }};
var a = f(o);
a.lastIndex = 7;
assert.sameValue(f("abab"), "axax");
assert.sameValue(f("abab"), "axax");
seen.push(a, f(o));
assert.sameValue(a.lastIndex, 7);
assert.sameValue(seen[1].lastIndex, 0);
check(2);

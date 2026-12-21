// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "method found through a proxy"
flags: [noStrict, noRepeat]
noRepeatReason: "it deletes RegExp.prototype.exec"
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
delete RegExp.prototype.exec;
Object.setPrototypeOf(RegExp.prototype, new Proxy({}, {get(t, k, r) { seen.push(r); return function () { return 1; }; }}));
for (var i = 0; i < 2; i++) {
	assert.sameValue(/b/.exec("ab"), 1);
}
check(2);

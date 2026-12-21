// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "symbol methods"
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
[Symbol.replace, Symbol.match, Symbol.search, Symbol.split].forEach(function (k) {
	var f = RegExp.prototype[k];
	Object.defineProperty(RegExp.prototype, k, {get() { seen.push(this); return f; }});
	for (var i = 0; i < 2; i++) {
		assert.sameValue("ab".replace(/b/g, "x"), "ax");
		assert.sameValue("ab".match(/b/)[0], "b");
		assert.sameValue("ab".search(/b/), 1);
		assert.compareArray("a,b".split(/,/), ["a", "b"]);
	}
	Object.defineProperty(RegExp.prototype, k, {value: f});
	check(k === Symbol.match ? 4 : 2);
	seen = [];
});

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "prototype modified during split"
flags: [noStrict]
---*/

// Warm the built-ins before modifying the RegExp objects.
var log = [];
var warm = ["abab".replace(/b/g, "x"), "a,b".split(/,/), "abab".match(/b/g), /b/g.flags, [..."ab".matchAll(/b/g)]];
var re = /,/;
assert.compareArray("a,b;c".split(re, {valueOf() { re.compile(";"); return 10; }}), ["a", "b;c"]);
var exec = RegExp.prototype.exec;
try {
	assert.compareArray("a,b".split(/,/, {valueOf() {
		RegExp.prototype.exec = function () { log.push("exec"); return null; };
		return 10;
	}}), ["a,b"]);
} finally {
	RegExp.prototype.exec = exec;
}
assert.sameValue(log.length > 0, true);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "exec assigned after a new prototype property"
flags: [noStrict, noRepeat]
noRepeatReason: "it starts with the original RegExp.prototype.exec"
---*/

// The built-ins see an exec assigned after RegExp.prototype got new properties, which may move
// the storage of its properties.
var log = [];
assert.sameValue("abab".replace(/b/g, "x"), "axax");
assert.sameValue(/b/.test("ab"), true);
for (var i = 0; i < 20; i++) RegExp.prototype["extra" + i] = i;
assert.sameValue("abab".replace(/b/g, "x"), "axax");
assert.sameValue(/b/.test("ab"), true);
RegExp.prototype.exec = function (s) { log.push("exec"); return null; };
assert.sameValue("abab".replace(/b/g, "x"), "abab");
assert.sameValue(/b/.test("ab"), false);
assert.sameValue(log.length, 2);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "properties added to built-in objects"
flags: [noStrict, noRepeat]
noRepeatReason: "it counts the properties that it adds to built-in objects"
---*/

var before = Object.getOwnPropertyNames(Math).length;
Math.extra = 1;
var names = Object.getOwnPropertyNames(Math);
var s = 0;
for (var i = 0; i < 3; i++) s += Math.abs(-1) + Math.extra;
assert.sameValue(names.length - before, 1);
assert.sameValue(names[names.length - 1], "extra");
assert.compareArray(Object.keys(Math), ["extra"]);
assert.sameValue(s, 6);
for (var i = 0; i < 9; i++) Boolean["p" + i] = i;
assert.compareArray(Object.getOwnPropertyNames(Boolean).slice(0, 4), ["length", "name", "prototype", "p0"]);
assert.sameValue(Boolean.length, 1);
assert.sameValue(Boolean.p8, 8);
assert.sameValue(Object.keys(Boolean).length, 9);
delete Boolean.p0;
Object.defineProperty(Math, "abs", {enumerable: true});
assert.sameValue(Object.getOwnPropertyNames(Boolean).length, 11);
assert.sameValue(Boolean.name, "Boolean");
assert.compareArray(Object.keys(Math), ["abs", "extra"]);

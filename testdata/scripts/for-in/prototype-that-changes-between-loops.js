// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "prototype that changes between loops"
flags: [noStrict]
---*/

var p = Object.defineProperty({}, "h", {value: 0, configurable: true});
var o = Object.create(p);
o.a = 0;
function keys() {
	var result = [];
	for (var k in o) result.push(k);
	return result;
}
assert.compareArray(keys(), ["a"]);
p.x = 0;
assert.compareArray(keys(), ["a", "x"]);
delete p.x;
assert.compareArray(keys(), ["a"]);
p.y = 0;
assert.compareArray(keys(), ["a", "y"]);
Object.defineProperty(p, "h", {enumerable: true});
assert.compareArray(keys(), ["a", "h", "y"]);

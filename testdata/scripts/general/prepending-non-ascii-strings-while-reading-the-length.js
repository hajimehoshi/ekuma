// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "prepending non-ASCII strings while reading the length"
flags: [noStrict]
---*/

var s = "", n = 0, bad = [];
for (var i = 0; i < 40; i++) { s = "a" + s; n++; }
var parts = ["é", "x", "\u{1F600}"];
for (var i = 0; i < 60; i++) {
	var p = parts[i % 3];
	s = p + s;
	n += p.length;
	if (s.length !== n) bad.push(i);
}
assert.sameValue(bad.length, 0);
assert.sameValue(s.length, 120);
assert.sameValue(s.slice(0, 4) === "\u{1F600}xé", true);
assert.sameValue(s.indexOf("a"), 80);
assert.sameValue(s.codePointAt(0), 0x1F600);

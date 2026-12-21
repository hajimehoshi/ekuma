// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "string units read at a warm site"
---*/

// Units read with constant and computed indices from strings of each kind: ASCII or not,
// short enough to be packed in the value or not, and built by appending or by prepending.
// An index past the end and one that is not an integer read String.prototype.
String.prototype[60] = "p";
String.prototype[1.5] = "f";
function units(s, i) {
	return [s[0], s[1], s[i], s[i + 1], s[i - 0.5], s[-0], s[60], s[-1]];
}
var appended = "", prepended = "";
for (var n = 0; n < 40; n++) {
	appended += "ab";
	prepended = "cd" + prepended;
}
var strings = [
	"the quick brown fox jumped over the lazy dog",
	"été and some more text after it",
	"abc",
	appended,
	prepended,
];
for (var k = 0; k < 3; k++) {
	assert.compareArray(units(strings[0], 2), ["t", "h", "e", " ", "f", "t", "p", undefined]);
	assert.compareArray(units(strings[1], 2), ["é", "t", "é", " ", "f", "é", "p", undefined]);
	assert.compareArray(units(strings[2], 2), ["a", "b", "c", undefined, "f", "a", "p", undefined]);
	assert.compareArray(units(strings[3], 2), ["a", "b", "a", "b", "f", "a", "a", undefined]);
	assert.compareArray(units(strings[4], 2), ["c", "d", "c", "d", "f", "c", "c", undefined]);
}

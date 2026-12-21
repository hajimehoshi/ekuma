// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "regexp matches of ASCII and other subjects in turn"
---*/

// One regular expression matched against subjects that alternate between ASCII and not, short
// enough to be packed in the value or not. A character of the others spans several bytes.
var re = /..c/, g = /..c/g;
var subjects = ["abc", "ééc", "xyc", "ééc", "a longer string that ends in abc", "a longer string that ends in ééc"];
var matches = ["abc", "ééc", "xyc", "ééc", "abc", "ééc"];
for (var k = 0; k < 2; k++) {
	for (var i = 0; i < subjects.length; i++) {
		var s = subjects[i];
		assert.sameValue(re.exec(s)[0], matches[i]);
		assert.sameValue(s.replace(g, "-").slice(-2), i < 4 ? "-" : " -");
		assert.sameValue(s.split(re).length, 2);
	}
}

assert.sameValue("ab".repeat(500).match(/a/g).length, 500);

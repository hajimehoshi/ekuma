// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a[++i] and a[i++] read holes through the prototype chain, see arrays that a getter changes, and step large and negative zero counters as other updates do"
---*/

function prefix(a, i, n, expected, index) {
	var v = [];
	for (var k = 0; k < n; k++) v.push(a[++i]);
	assert.compareArray(v, expected);
	assert.sameValue(i, index);
}
function postfix(a, i, n, expected, index) {
	var v = [];
	for (var k = 0; k < n; k++) v.push(a[i++]);
	assert.compareArray(v, expected);
	assert.sameValue(i, index);
}

for (var n = 0; n < 3; n++) {
	Array.prototype[1] = "array";
	Object.prototype[3] = "object";
	prefix([1, , 3, , 5], -1, 5, [1, "array", 3, "object", 5], 4);
	postfix([1, , 3, , 5], 0, 5, [1, "array", 3, "object", 5], 5);
	delete Array.prototype[1];
	delete Object.prototype[3];

	// 2 ** 53 + 1 is 2 ** 53, so the postfix read uses the same key twice.
	postfix({ "9007199254740992": "2^53" }, 2 ** 53, 2, ["2^53", "2^53"], 9007199254740992);
	postfix([1, 2], -0, 1, [1], 1);

	var shrink = [1, 2, 3, 4, 5];
	Object.defineProperty(shrink, 1, { get() { shrink.length = 3; return "shrunk"; }, configurable: true });
	prefix(shrink, -1, 5, [1, "shrunk", 3, undefined, undefined], 4);
	var holes = [1, 2, 3, 4];
	Object.defineProperty(holes, 1, { get() { delete holes[2]; return "deleted"; }, configurable: true });
	postfix(holes, 0, 4, [1, "deleted", undefined, 4], 4);
}

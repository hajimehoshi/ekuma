// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "properties of shapes of every size"
flags: [noStrict]
---*/

for (var n = 1; n <= 10; n++) {
	var o = {};
	for (var i = 0; i < n; i++) o["p" + i] = i;
	var s = 0;
	for (var i = 0; i < n; i++) s += o["p" + i];
	var a = Object.assign({}, o), b = Object.assign({}, o);
	Object.defineProperty(a, "p0", {enumerable: false});
	delete b["p" + (n - 1)];
	assert.sameValue(s, n * (n - 1) / 2);
	assert.sameValue("q" in o, false);
	assert.sameValue(Object.keys(a).length, n - 1);
	assert.compareArray(Object.keys(b), Array.from({length: n - 1}, (_, i) => "p" + i));
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Appending and prepending short and empty strings preserve the text and length"
---*/

function build() {
	let a = "";
	let b = "";
	let c = "";
	let d = "";
	let aliased = "";
	const seen = [];
	for (let i = 0; i < 40; i++) {
		a += "ab";
		a += "";
		b = "xy" + b;
		b = "" + b;
		c += "0123456789ab";
		d = "abcdefghijkl" + d;
		aliased += "z";
		seen.push(aliased.length);
	}
	assert.sameValue(a.length, 80);
	assert.sameValue(a.slice(0, 4), "abab");
	assert.sameValue(a.slice(-4), "abab");
	assert.sameValue(b.length, 80);
	assert.sameValue(b.slice(0, 4), "xyxy");
	assert.sameValue(b.slice(-4), "xyxy");
	assert.sameValue(c.length, 480);
	assert.sameValue(c.slice(0, 12), "0123456789ab");
	assert.sameValue(c.slice(-12), "0123456789ab");
	assert.sameValue(d.length, 480);
	assert.sameValue(d.slice(0, 12), "abcdefghijkl");
	assert.sameValue(d.slice(-12), "abcdefghijkl");
	assert.sameValue(aliased.length, 40);
	assert.sameValue(seen[39], 40);
}
build();

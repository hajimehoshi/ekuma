// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Iterator.prototype.toArray and Array.from keep every value of an iterator, also when -0, another number or a string follows integers"
---*/

function* generate(n, f) {
	for (let i = 0; i < n; i++) yield f(i);
}
function replaceAt(index, value) {
	return (i) => i === index ? value : i;
}

const integer = (i) => i;
const half = (i) => i + 0.5;
const string = (i) => "s" + i;

for (const [n, f] of [
	[0, integer],
	[16, integer],
	[17, integer],
	[128, integer],
	[1000, integer],
	[17, half],
	[200, half],
	[200, string],
	[3, replaceAt(1, "a")],
	[200, replaceAt(5, -0)],
	[200, replaceAt(20, -0)],
	[200, replaceAt(128, -0)],
	[200, replaceAt(16, 16.5)],
	[200, replaceAt(128, 128.5)],
	[200, replaceAt(150, 150.5)],
	[200, replaceAt(10, "x")],
	[200, replaceAt(150, "x")],
]) {
	const expected = new Array(n);
	for (let i = 0; i < n; i++) expected[i] = f(i);
	assert.compareArray(generate(n, f).toArray(), expected, "toArray of a generator");
	assert.compareArray(expected.values().toArray(), expected, "toArray of an array iterator");
	assert.compareArray(Array.from(generate(n, f)), expected, "Array.from");
}

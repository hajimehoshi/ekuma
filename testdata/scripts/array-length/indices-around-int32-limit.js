// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Sparse array stores, push and pop update the length across 2 ** 31"
---*/

const a = [];
a[0x7fffffff] = 10;
a[0x80000000] = 20;
a[0x80000001] = 30;
assert.sameValue(a.length, 0x80000002);
assert.sameValue(a[0x7fffffff], 10);
assert.sameValue(a[0x80000000], 20);
assert.sameValue(a[0x80000001], 30);

for (const [length, value] of [[0x7fffffff, 99], [0x80000000, 77]]) {
	const b = [];
	b.length = length;
	assert.sameValue(b.push(value), length + 1);
	assert.sameValue(b[length], value);
	assert.sameValue(b.pop(), value);
	assert.sameValue(b.length, length);
}

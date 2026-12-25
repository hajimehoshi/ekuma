// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "const {} = v and const { ...rest } = v accept numbers and strings and throw a TypeError for null and undefined, also in a generator"
---*/

function plain(v) {
	const {} = v;
	const { ...rest } = v;
	return typeof rest;
}
function* gen(v) {
	const {} = v;
	const { ...rest } = v;
	yield typeof rest;
}
for (const v of [{}, 42, "hi"]) {
	assert.sameValue(plain(v), "object");
	assert.sameValue(gen(v).next().value, "object");
}
for (const v of [null, undefined]) {
	assert.throws(TypeError, () => plain(v));
	assert.throws(TypeError, () => gen(v).next());
}

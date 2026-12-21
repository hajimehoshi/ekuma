// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "context objects"
flags: [noStrict]
---*/

var s = Symbol("s");
var expected = [
	["method", "#m", true, true, ["has", "get"]],
	["getter", "g", false, false, ["has", "get"]],
	["setter", s, false, false, ["has", "set"]],
	["accessor", "#a", false, true, ["has", "get", "set"]],
	["field", "1", false, false, ["has", "get", "set"]],
	["class", "C", undefined, undefined, []],
];
var index = 0;
function dec(value, ctx) {
	const [kind, name, isStatic, isPrivate, access] = expected[index++];
	const keys = ["kind", "name"];
	if (kind !== "class") keys.push("static", "private", "access");
	keys.push("addInitializer", "metadata");
	assert.compareArray(Object.keys(ctx), keys);
	assert.sameValue(ctx.kind, kind);
	assert.sameValue(ctx.name, name);
	assert.sameValue(ctx.static, isStatic);
	assert.sameValue(ctx.private, isPrivate);
	assert.compareArray(Object.keys(ctx.access ?? {}), access);
}
@dec class C {
	@dec static #m() {}
	@dec get g() {}
	@dec set [s](v) {}
	@dec accessor #a;
	@dec 1 = 0;
}
assert.sameValue(index, expected.length);

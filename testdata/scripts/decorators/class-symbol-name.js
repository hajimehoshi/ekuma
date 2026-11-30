// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "ClassDecoratorContext.name stringifies Symbol property keys while member decorators keep raw Symbols"
---*/

const out = [];
const d = (v, ctx) => {
	out.push([typeof ctx.name, ctx.name, v.name]);
};

const o = {
	[Symbol("foo")]: @d class {},
	[Symbol()]: @d class {},
	[Symbol("")]: @d class {},
};
void o;

assert.sameValue(
	JSON.stringify(out),
	'[["string","[foo]","[foo]"],["string","",""],["string","[]","[]"]]'
);

// Computed class field initializer with a Symbol key.
const fieldOut = [];
const symField = Symbol("bar");
class Outer {
	[symField] = @((v, ctx) => {
		fieldOut.push([typeof ctx.name, ctx.name, v.name]);
	}) class {};
}
new Outer();
assert.sameValue(JSON.stringify(fieldOut), '[["string","[bar]","[bar]"]]');

// Bare anonymous class expression still gets undefined.
let bareName = "unset";
(@((v, ctx) => { bareName = ctx.name; }) class {});
assert.sameValue(bareName, undefined);

// Member decorators with Symbol keys still receive the raw Symbol.
const symMethod = Symbol("m");
let memberName;
class WithMember {
	@((v, ctx) => { memberName = ctx.name; })
	[symMethod]() {}
}
void WithMember;
assert.sameValue(memberName, symMethod);

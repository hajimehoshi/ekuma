// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Decorator context.name for unnamed class expressions, context/access key order, and builtin function names"
---*/

let unnamedInfo;
(@((v, ctx) => {
	unnamedInfo = {
		type: typeof ctx.name,
		val: ctx.name,
		keys: Object.keys(ctx),
		addInitName: ctx.addInitializer.name,
	};
}) class {});
assert.sameValue(unnamedInfo.type, "undefined");
assert.sameValue(unnamedInfo.val, undefined);
assert.sameValue(JSON.stringify(unnamedInfo.keys), '["kind","name","addInitializer","metadata"]');
assert.sameValue(unnamedInfo.addInitName, "");

// An anonymous class named after an empty-string property key gets ctx.name === "".
let emptyKeyName;
const obj = { "": @((v, ctx) => { emptyKeyName = ctx.name; }) class {} };
void obj;
assert.sameValue(emptyKeyName, "");

// Member decorator context / access key order and function names.
const seen = {};
class C {
	@((v, ctx) => {
		seen.field = {
			ctxKeys: Object.keys(ctx),
			accessKeys: Object.keys(ctx.access),
			addInitName: ctx.addInitializer.name,
			hasName: ctx.access.has.name,
			getName: ctx.access.get.name,
			setName: ctx.access.set.name,
		};
	})
	f = 1;

	@((v, ctx) => {
		seen.method = {
			ctxKeys: Object.keys(ctx),
			accessKeys: Object.keys(ctx.access),
		};
	})
	m() {}

	@((v, ctx) => {
		seen.setter = {
			ctxKeys: Object.keys(ctx),
			accessKeys: Object.keys(ctx.access),
		};
	})
	set s(v) {}
}
void C;

assert.sameValue(
	JSON.stringify(seen.field),
	'{"ctxKeys":["kind","name","static","private","access","addInitializer","metadata"],"accessKeys":["has","get","set"],"addInitName":"","hasName":"","getName":"","setName":""}'
);
assert.sameValue(
	JSON.stringify(seen.method),
	'{"ctxKeys":["kind","name","static","private","access","addInitializer","metadata"],"accessKeys":["has","get"]}'
);
assert.sameValue(
	JSON.stringify(seen.setter),
	'{"ctxKeys":["kind","name","static","private","access","addInitializer","metadata"],"accessKeys":["has","set"]}'
);

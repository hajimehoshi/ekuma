// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "strict direct eval inside a non-strict function with an eval scope passes undefined (not the eval scope) as this"
flags: [noStrict]
---*/

function testStrictEvalThis() {
	eval("function g() { 'use strict'; return this; }");
	eval("function s() { return this; }");

	// Direct calls, optional calls, parenthesized calls, tagged templates,
	// nested strict eval, closures, and class computed keys/static fields.
	var results = eval(`
		"use strict";
		var r = [];
		r.push(g());
		r.push(s());
		r.push(eval("g()"));
		r.push(eval("s()"));
		r.push(g?.());
		r.push(s?.());
		r.push((g)());
		r.push((s)());
		r.push(g\`tag\`);
		r.push(s\`tag\`);

		var arrow = () => g();
		var fn = function() { return g(); };
		var sloppyFn = function() { return s(); };
		r.push(arrow());
		r.push(fn());
		r.push(sloppyFn());

		var keyThis;
		class C {
			[(keyThis = g(), "m")]() {}
			static f = g();
		}
		r.push(keyThis);
		r.push(C.f);
		r;
	`);

	assert.sameValue(results[0], undefined, "g()");
	assert.sameValue(results[1], globalThis, "s()");
	assert.sameValue(results[2], undefined, "nested strict eval g()");
	assert.sameValue(results[3], globalThis, "nested strict eval s()");
	assert.sameValue(results[4], undefined, "g?.()");
	assert.sameValue(results[5], globalThis, "s?.()");
	assert.sameValue(results[6], undefined, "(g)()");
	assert.sameValue(results[7], globalThis, "(s)()");
	assert.sameValue(results[8], undefined, "tagged template g");
	assert.sameValue(results[9], globalThis, "tagged template s");
	assert.sameValue(results[10], undefined, "arrow closure g()");
	assert.sameValue(results[11], undefined, "function closure g()");
	assert.sameValue(results[12], globalThis, "function closure s()");
	assert.sameValue(results[13], undefined, "class computed key g()");
	assert.sameValue(results[14], undefined, "class static field g()");

	// A with-bound function still receives the with object as this, while an
	// outer eval-bound function still receives undefined.
	var withObj = {
		w() {
			"use strict";
			return this;
		}
	};
	with (withObj) {
		var wRes = eval(`
			"use strict";
			[w(), g()];
		`);
		assert.sameValue(wRes[0], withObj, "with-bound function receives with object");
		assert.sameValue(wRes[1], undefined, "eval-bound function behind with receives undefined");
	}
}

testStrictEvalThis();

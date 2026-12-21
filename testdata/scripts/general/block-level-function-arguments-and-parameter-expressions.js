// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "block-level function arguments and parameter expressions"
flags: [noStrict]
---*/

// Under current ECMA-262 FunctionDeclarationInstantiation and Annex B.3.2.1,
// only a formal parameter named arguments suppresses block-level hoisting; the
// implicit arguments object does not, even with parameter expressions.
function f(a = 0) {
	function arguments() { return "top"; }
	{ function arguments() { return "block"; } }
	return arguments();
}
function g({a}) {
	function arguments() { return "top"; }
	{ function arguments() { return "block"; } }
	return arguments();
}
assert.sameValue(f(), "block");
assert.sameValue(g({}), "block");

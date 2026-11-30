// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "A lexical declaration named arguments shadows the arguments object, and a var declaration does not"
flags: [noStrict]
---*/

function catchName(fn) {
	try {
		fn();
		return "ok";
	} catch (e) {
		return e.name;
	}
}

function fConst() { const arguments = 1; arguments = 2; return arguments; }
assert.sameValue(catchName(fConst), "TypeError", "an assignment to a const declaration");

function fUsing() { using arguments = { [Symbol.dispose]() {} }; arguments = 2; }
assert.sameValue(catchName(fUsing), "TypeError", "an assignment to a using declaration");

function fEvalTDZ(a) { eval("arguments[0] = 999"); let arguments = "local"; return a; }
assert.sameValue(catchName(() => fEvalTDZ(55)), "ReferenceError", "an eval before a let declaration");

function fEvalRedecl() { let arguments = 2; eval("var arguments = 1;"); return arguments; }
assert.sameValue(catchName(fEvalRedecl), "SyntaxError", "an eval that declares a var over a let declaration");

function fVar(a) { var arguments; return arguments[0]; }
assert.sameValue(fVar(7), 7, "a var declaration");

function fParamDefault(a = arguments[0]) { let arguments = 10; return a + arguments; }
assert.sameValue(fParamDefault(5), 15, "a parameter default before a let declaration in the body");

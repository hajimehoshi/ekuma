// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Sloppy eval in catch clauses distinguishes catch bindings from enclosing bindings"
flags: [noStrict]
---*/

function c1() {
	var e = 1;
	let inner;
	try { throw 2; } catch (e) {
		eval("function e() { return 99; }");
		inner = e;
	}
	assert.sameValue(inner, 2);
	assert.sameValue(typeof e, "function");
	assert.sameValue(e(), 99);
}
function c2() {
	var e = 1;
	try { throw 2; } catch (e) {
		eval("{ function e() { return 88; } }");
	}
	assert.sameValue(typeof e, "function");
	assert.sameValue(e(), 88);
}
function c3(e) {
	try { throw 2; } catch (e) {
		eval("function e() { return 77; }");
	}
	assert.sameValue(typeof e, "function");
	assert.sameValue(e(), 77);
}
function c4() {
	var e = 1;
	let inner;
	try { throw 2; } catch (e) {
		eval("var e = 3; inner = e;");
	}
	assert.sameValue(inner, 3);
	assert.sameValue(e, 1);
}
function c5() {
	var e = 1;
	try { throw 2; } catch (e) {
		eval("eval('function e() { return 66; }')");
	}
	assert.sameValue(typeof e, "function");
	assert.sameValue(e(), 66);
}
function c6() {
	var e = 1;
	try { throw 2; } catch (e) {
		try { throw 3; } catch (e) {
			eval("function e() { return 55; }");
		}
	}
	assert.sameValue(typeof e, "function");
	assert.sameValue(e(), 55);
}
function c7() {
	try { throw { e: 1 }; } catch ({ e }) {
		eval("function e() {}");
	}
}
function c8() {
	{
		let e = 1;
		try { throw 2; } catch (e) {
			eval("function e() {}");
		}
	}
}

c1();
c2();
c3(1);
c4();
c5();
c6();
assert.throws(SyntaxError, c7);
assert.throws(SyntaxError, c8);

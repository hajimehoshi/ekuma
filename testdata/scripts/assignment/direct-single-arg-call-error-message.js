// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "OpCall1 error messages report the callee value rather than an unrelated prior assignment, while OpCallGlobal1 reports the global name"
---*/

// 1. Untaken if branch must not leak property name into OpCall1 TypeError.
(function() {
	var o = { secretName: 999 };
	function run(cond) {
		let f = 123;
		if (cond) {
			f = o.secretName;
		}
		f(1);
	}
	var msg = "";
	try {
		run(false);
	} catch (e) {
		assert.sameValue(e instanceof TypeError, true);
		msg = e.message;
	}
	assert.sameValue(msg, "123 is not a function");
})();

// 2. Aborted try block must not leak property name into OpCall1 TypeError.
(function() {
	var o = { hiddenProp: 999 };
	function run() {
		let f = 456;
		try {
			throw new Error("abort");
			f = o.hiddenProp;
		} catch (e) {}
		f(1);
	}
	var msg = "";
	try {
		run();
	} catch (e) {
		assert.sameValue(e instanceof TypeError, true);
		msg = e.message;
	}
	assert.sameValue(msg, "456 is not a function");
})();

// 3. Copied global into a local variable must report the value, not the global name.
(function() {
	globalThis.copiedGlobalNotFn = 789;
	try {
		function run() {
			let f = copiedGlobalNotFn;
			f(1);
		}
		var msg = "";
		try {
			run();
		} catch (e) {
			assert.sameValue(e instanceof TypeError, true);
			msg = e.message;
		}
		assert.sameValue(msg, "789 is not a function");
	} finally {
		delete globalThis.copiedGlobalNotFn;
	}
})();

// 4. OpCallGlobal1 preserves the global name in its TypeError message.
(function() {
	globalThis.directGlobalNotFn = 123;
	try {
		function run() {
			directGlobalNotFn(1);
		}
		var msg = "";
		try {
			run();
		} catch (e) {
			assert.sameValue(e instanceof TypeError, true);
			msg = e.message;
		}
		assert.sameValue(msg, "directGlobalNotFn is not a function");
	} finally {
		delete globalThis.directGlobalNotFn;
	}
})();

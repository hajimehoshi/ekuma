// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a loop that reads a variable of an outer function sees the bindings of its blocks, switch, catch clause and class, which shadow it"
---*/

assert.sameValue((function() {
	const x = 100;
	return (function() {
		let sum = 0;
		for (let i = 0; i < 4; i++) {
			sum += x;
			{ const x = i; sum += x; }
			switch (i) { case 1: let x = 10; sum += x; break; }
			try { throw i; } catch (x) { sum += x; }
		}
		return sum;
	})();
})(), 422);

assert.sameValue((function() {
	const C = 7;
	return (function() {
		let sum = 0;
		for (let i = 0; i < 3; i++) {
			sum += C;
			const k = class C { static v() { return typeof C; } };
			sum += k.v().length;
		}
		return sum;
	})();
})(), 45);

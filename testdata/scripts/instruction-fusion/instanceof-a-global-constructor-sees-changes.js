// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "instanceof with a global constructor sees another value of the global, another prototype and Symbol.hasInstance"
---*/

const results = (function() {
	globalThis.InstanceofBox = function InstanceofBox(v) { this.v = v; };
	const out = [];
	try {
		const b = new InstanceofBox(1);
		const check = function(x) {
			let branch = 0;
			if (x instanceof InstanceofBox) {
				branch = 1;
			}
			if (!(x instanceof InstanceofBox)) {
				branch += 10;
			}
			return [x instanceof InstanceofBox, branch];
		};
		out.push(check(b), check({}), check(null), check("s"), check(42));

		// The global holds another constructor.
		const OldBox = InstanceofBox;
		globalThis.InstanceofBox = function OtherBox() {};
		out.push(check(b), check(new InstanceofBox()));

		// The constructor gets another prototype object.
		globalThis.InstanceofBox = OldBox;
		out.push(check(b));
		OldBox.prototype = {};
		out.push(check(b));

			Object.defineProperty(OldBox, Symbol.hasInstance, {
			value: function(v) { return v === 99; },
			configurable: true,
		});
		out.push(check(b), check(99));

		// The left operand is evaluated before the undeclared global throws.
		let lhsRan = false;
		try {
			((lhsRan = true), b) instanceof noSuchConstructor;
		} catch (e) {
			out.push([lhsRan, e instanceof ReferenceError]);
		}
	} finally {
		delete globalThis.InstanceofBox;
	}
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	true, 1,
	false, 10,
	false, 10,
	false, 10,
	false, 10,
	false, 10,
	true, 1,
	true, 1,
	false, 10,
	false, 10,
	true, 1,
	true, true,
]);

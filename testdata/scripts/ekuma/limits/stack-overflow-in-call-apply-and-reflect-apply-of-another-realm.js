// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a generator called at the depth limit through call, apply or Reflect.apply of another realm throws a RangeError of that realm"
---*/

const realmB = $262.createRealm().global;

{
	function* gen() {}
	const callB = realmB.Function.prototype.call;
	const applyB = realmB.Function.prototype.apply;
	const reflectApplyB = realmB.Reflect.apply;

	function tailCallWrapper() {
		"use strict";
		return callB.call(gen, null);
	}
	function tailApplyWrapper() {
		"use strict";
		return applyB.call(gen, null, []);
	}
	function tailReflectApplyWrapper() {
		"use strict";
		return reflectApplyB(gen, null, []);
	}

	for (const [name, fn] of [
		["Function.prototype.call", tailCallWrapper],
		["Function.prototype.apply", tailApplyWrapper],
		["Reflect.apply", tailReflectApplyWrapper],
	]) {
		let caught;
		let ran = false;
		function reachLimit() {
			try {
				[0].forEach(reachLimit);
			} catch (e) {
				if (!ran) {
					ran = true;
					try {
						fn();
					} catch (err) {
						caught = err;
					}
				}
			}
		}
		reachLimit();
		assert.sameValue(caught instanceof realmB.RangeError, true, name + " throws wrapper realm RangeError");
		assert.sameValue(caught instanceof RangeError, false, name + " does not throw caller realm RangeError");
	}
}

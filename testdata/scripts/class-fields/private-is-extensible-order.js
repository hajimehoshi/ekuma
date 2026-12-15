// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "PrivateFieldAdd and PrivateMethodOrAccessorAdd check duplicates before IsExtensible and check IsExtensible per distinct PrivateElement"
---*/

function assertThrows(Ctor, fn) {
	let caught = null;
	try {
		fn();
	} catch (e) {
		caught = e;
	}
	assert.sameValue(caught instanceof Ctor, true);
}

// 1. Duplicate check must precede IsExtensible for fields, methods, and accessors.
{
	class Base {
		constructor(o) {
			return o;
		}
	}

	function makeThrowOnSecondProxy() {
		let calls = 0;
		const proxy = new Proxy({}, {
			isExtensible(t) {
				calls++;
				if (calls > 1) {
					throw new RangeError("unexpected second isExtensible trap");
				}
				return Reflect.isExtensible(t);
			},
		});
		return {
			proxy,
			get calls() { return calls; },
		};
	}

	class FieldDup extends Base {
		#x = 1;
	}
	{
		const { proxy, calls: _ } = makeThrowOnSecondProxy();
		new FieldDup(proxy);
		assertThrows(TypeError, () => {
			new FieldDup(proxy);
		});
	}

	class MethodDup extends Base {
		#m() { return 1; }
	}
	{
		const p = makeThrowOnSecondProxy();
		new MethodDup(p.proxy);
		assert.sameValue(p.calls, 1);
		assertThrows(TypeError, () => {
			new MethodDup(p.proxy);
		});
		assert.sameValue(p.calls, 1);
	}

	class AccessorDup extends Base {
		get #a() { return 1; }
		set #a(v) {}
	}
	{
		const p = makeThrowOnSecondProxy();
		new AccessorDup(p.proxy);
		assert.sameValue(p.calls, 1);
		assertThrows(TypeError, () => {
			new AccessorDup(p.proxy);
		});
		assert.sameValue(p.calls, 1);
	}
}

// 2. IsExtensible runs once per distinct PrivateElement (paired getter+setter counts as one).
{
	class Base {
		constructor(o) {
			return o;
		}
	}

	class TwoMethods extends Base {
		#m1() { return 1; }
		#m2() { return 2; }
	}
	let calls = 0;
	const p1 = new Proxy({}, {
		isExtensible(t) {
			calls++;
			return Reflect.isExtensible(t);
		},
	});
	new TwoMethods(p1);
	assert.sameValue(calls, 2);

	// Returning false on the 2nd private method must throw TypeError.
	let calls2 = 0;
	const target2 = {};
	const p2 = new Proxy(target2, {
		isExtensible(t) {
			calls2++;
			if (calls2 === 2) {
				Object.preventExtensions(t);
				return false;
			}
			return true;
		},
	});
	assertThrows(TypeError, () => {
		new TwoMethods(p2);
	});
	assert.sameValue(calls2, 2);

	// Combined getter+setter pair is one PrivateElement; a separate method is a second.
	class AccessorAndMethod extends Base {
		get #a() { return 1; }
		set #a(v) {}
		#m() { return 2; }
	}
	let calls3 = 0;
	const p3 = new Proxy({}, {
		isExtensible(t) {
			calls3++;
			return Reflect.isExtensible(t);
		},
	});
	new AccessorAndMethod(p3);
	assert.sameValue(calls3, 2);
}

// 3. Reentrant isExtensible trap adding the same private field throws TypeError cleanly.
{
	class Base {
		constructor(o) {
			return o;
		}
	}
	let reentered = false;
	class ReentrantField extends Base {
		#f = 1;
	}
	const p = new Proxy({}, {
		isExtensible(t) {
			if (!reentered) {
				reentered = true;
				new ReentrantField(p);
			}
			return Reflect.isExtensible(t);
		},
	});
	assertThrows(TypeError, () => {
		new ReentrantField(p);
	});
	assert.sameValue(reentered, true);
}

// 4. Decorated class static private methods/accessors install on original F (not P),
// while static private fields install on replacement P and check IsExtensible per field.
{
	let calls = 0;
	class R { static [Symbol.metadata] = null; }
	const P = new Proxy(R, {
		isExtensible(t) {
			calls++;
			return Reflect.isExtensible(t);
		},
	});
	@(() => P)
	class D {
		static #m1() { return 1; }
		static get #a() { return 2; }
		static set #a(v) {}
		static #m2() { return 3; }
		static #f1 = 10;
		static #f2 = 20;
	}
	assert.sameValue(calls, 2);
}

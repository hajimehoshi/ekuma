// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "PrivateFieldAdd and InitializeInstanceElements check IsExtensible before duplicate checks and check IsExtensible once for private methods/accessors without partial initialization"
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

// 1. IsExtensible must precede duplicate checks for fields, methods, and accessors.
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
					throw new RangeError("second isExtensible trap");
				}
				return Reflect.isExtensible(t);
			},
		});
		return {
			proxy,
			get calls() { return calls; },
		};
	}

	function makeCountingProxy() {
		let calls = 0;
		const proxy = new Proxy({}, {
			isExtensible(t) {
				calls++;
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
		const p = makeThrowOnSecondProxy();
		new FieldDup(p.proxy);
		assert.sameValue(p.calls, 1);
		assertThrows(RangeError, () => {
			new FieldDup(p.proxy);
		});
		assert.sameValue(p.calls, 2);

		const p2 = makeCountingProxy();
		new FieldDup(p2.proxy);
		assert.sameValue(p2.calls, 1);
		assertThrows(TypeError, () => {
			new FieldDup(p2.proxy);
		});
		assert.sameValue(p2.calls, 2);
	}

	class MethodDup extends Base {
		#m1() { return 1; }
		#m2() { return 2; }
	}
	{
		const p = makeThrowOnSecondProxy();
		new MethodDup(p.proxy);
		assert.sameValue(p.calls, 1);
		assertThrows(RangeError, () => {
			new MethodDup(p.proxy);
		});
		assert.sameValue(p.calls, 2);

		const p2 = makeCountingProxy();
		new MethodDup(p2.proxy);
		assert.sameValue(p2.calls, 1);
		assertThrows(TypeError, () => {
			new MethodDup(p2.proxy);
		});
		assert.sameValue(p2.calls, 2);
	}

	class AccessorDup extends Base {
		get #a() { return 1; }
		set #a(v) {}
	}
	{
		const p = makeThrowOnSecondProxy();
		new AccessorDup(p.proxy);
		assert.sameValue(p.calls, 1);
		assertThrows(RangeError, () => {
			new AccessorDup(p.proxy);
		});
		assert.sameValue(p.calls, 2);

		const p2 = makeCountingProxy();
		new AccessorDup(p2.proxy);
		assert.sameValue(p2.calls, 1);
		assertThrows(TypeError, () => {
			new AccessorDup(p2.proxy);
		});
		assert.sameValue(p2.calls, 2);
	}
}

// 2. IsExtensible runs once for all private methods/accessors of a class (atomically)
// and once per private field.
{
	class Base {
		constructor(o) {
			return o;
		}
	}

	class TwoMethods extends Base {
		#m1() { return 1; }
		#m2() { return 2; }
		static hasM1(o) { return #m1 in o; }
		static hasM2(o) { return #m2 in o; }
	}
	let calls = 0;
	const p1 = new Proxy({}, {
		isExtensible(t) {
			calls++;
			return Reflect.isExtensible(t);
		},
	});
	new TwoMethods(p1);
	assert.sameValue(calls, 1);
	assert.sameValue(TwoMethods.hasM1(p1), true);
	assert.sameValue(TwoMethods.hasM2(p1), true);

	// Returning false from isExtensible must throw TypeError without partial initialization.
	let calls2 = 0;
	const p2 = new Proxy(Object.preventExtensions({}), {
		isExtensible(t) {
			calls2++;
			return Reflect.isExtensible(t);
		},
	});
	assertThrows(TypeError, () => {
		new TwoMethods(p2);
	});
	assert.sameValue(calls2, 1);
	assert.sameValue(TwoMethods.hasM1(p2), false);
	assert.sameValue(TwoMethods.hasM2(p2), false);

	// Throwing from isExtensible must propagate without partial initialization.
	let calls3 = 0;
	const p3 = new Proxy({}, {
		isExtensible() {
			calls3++;
			throw new RangeError("trap failed");
		},
	});
	assertThrows(RangeError, () => {
		new TwoMethods(p3);
	});
	assert.sameValue(calls3, 1);
	assert.sameValue(TwoMethods.hasM1(p3), false);
	assert.sameValue(TwoMethods.hasM2(p3), false);

	// Combined getter+setter pair and another method still only invoke isExtensible once.
	class AccessorAndMethod extends Base {
		get #a() { return 1; }
		set #a(v) {}
		#m() { return 2; }
		static check(o) { return o.#a + o.#m(); }
	}
	let calls4 = 0;
	const p4 = new Proxy({}, {
		isExtensible(t) {
			calls4++;
			return Reflect.isExtensible(t);
		},
	});
	new AccessorAndMethod(p4);
	assert.sameValue(calls4, 1);
	assert.sameValue(AccessorAndMethod.check(p4), 3);

	// Methods/accessors check once; each private field checks once after its initializer runs.
	class MethodsAndFields extends Base {
		#m1() { return 1; }
		#m2() { return 2; }
		#f1 = 10;
		#f2 = 20;
	}
	let calls5 = 0;
	const p5 = new Proxy({}, {
		isExtensible(t) {
			calls5++;
			return Reflect.isExtensible(t);
		},
	});
	new MethodsAndFields(p5);
	assert.sameValue(calls5, 3);
}

// 3. Reentrant isExtensible trap adding the same private field or methods throws TypeError cleanly.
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

	let reenteredM = false;
	class ReentrantMethods extends Base {
		#m1() { return 1; }
		#m2() { return 2; }
		static check(o) { return o.#m1() + o.#m2(); }
	}
	const pm = new Proxy({}, {
		isExtensible(t) {
			if (!reenteredM) {
				reenteredM = true;
				new ReentrantMethods(pm);
			}
			return Reflect.isExtensible(t);
		},
	});
	assertThrows(TypeError, () => {
		new ReentrantMethods(pm);
	});
	assert.sameValue(reenteredM, true);
	assert.sameValue(ReentrantMethods.check(pm), 3);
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

// 5. Non-adjacent private getter/setter pair installs atomically with one IsExtensible check
// (ordinary class: getter, then method, then setter).
{
	class Base {
		constructor(o) {
			return o;
		}
	}

	const log = [];
	let stored = "init";
	class NonAdjacent extends Base {
		get #x() {
			log.push("get:" + stored);
			return stored;
		}
		#m() {
			return "m";
		}
		set #x(v) {
			log.push("set:" + v);
			stored = v;
		}
		static read(o) { return o.#x; }
		static write(o, v) { o.#x = v; }
		static callM(o) { return o.#m(); }
		static hasX(o) { return #x in o; }
		static hasM(o) { return #m in o; }
	}

	let failCalls = 0;
	const nonExt = new Proxy(Object.preventExtensions({}), {
		isExtensible(t) {
			failCalls++;
			return Reflect.isExtensible(t);
		},
	});
	assertThrows(TypeError, () => {
		new NonAdjacent(nonExt);
	});
	assert.sameValue(failCalls, 1);
	assert.sameValue(NonAdjacent.hasX(nonExt), false);
	assert.sameValue(NonAdjacent.hasM(nonExt), false);

	let okCalls = 0;
	const proxy = new Proxy({}, {
		isExtensible(t) {
			okCalls++;
			return Reflect.isExtensible(t);
		},
	});
	new NonAdjacent(proxy);
	assert.sameValue(okCalls, 1);
	assert.sameValue(NonAdjacent.read(proxy), "init");
	NonAdjacent.write(proxy, "after");
	assert.sameValue(NonAdjacent.read(proxy), "after");
	assert.sameValue(NonAdjacent.callM(proxy), "m");
	assert.compareArray(log, ["get:init", "set:after", "get:after"]);
}

// 6. Decorated class with opposite declaration order (setter, then method, then getter),
// decorator replacement functions, and initializer order.
{
	class Base {
		constructor(o) {
			return o;
		}
	}

	const log = [];
	const inits = [];
	let stored = "init";

	function wrapSetter(fn, ctx) {
		ctx.addInitializer(() => inits.push("set"));
		return function (v) {
			log.push("wrapped-set:" + v);
			fn.call(this, v);
		};
	}
	function trackMethod(fn, ctx) {
		ctx.addInitializer(() => inits.push("m"));
		return fn;
	}
	function wrapGetter(fn, ctx) {
		ctx.addInitializer(() => inits.push("get"));
		return function () {
			const v = fn.call(this);
			log.push("wrapped-get:" + v);
			return v;
		};
	}

	@((c) => c)
	class DecoratedNonAdjacent extends Base {
		@wrapSetter
		set #x(v) {
			stored = v;
		}
		@trackMethod
		#m() {
			return "m";
		}
		@wrapGetter
		get #x() {
			return stored;
		}
		static read(o) { return o.#x; }
		static write(o, v) { o.#x = v; }
		static callM(o) { return o.#m(); }
		static hasX(o) { return #x in o; }
		static hasM(o) { return #m in o; }
	}

	let failCalls = 0;
	const nonExt = new Proxy(Object.preventExtensions({}), {
		isExtensible(t) {
			failCalls++;
			return Reflect.isExtensible(t);
		},
	});
	assertThrows(TypeError, () => {
		new DecoratedNonAdjacent(nonExt);
	});
	assert.sameValue(failCalls, 1);
	assert.sameValue(DecoratedNonAdjacent.hasX(nonExt), false);
	assert.sameValue(DecoratedNonAdjacent.hasM(nonExt), false);
	assert.sameValue(inits.length, 0);

	// On a normal extensible proxy, isExtensible runs once and method initializers run in declaration order.
	let okCalls = 0;
	const ok = new Proxy({}, {
		isExtensible(t) {
			okCalls++;
			return Reflect.isExtensible(t);
		},
	});
	new DecoratedNonAdjacent(ok);
	assert.sameValue(okCalls, 1);
	assert.compareArray(inits, ["set", "m", "get"]);
	assert.sameValue(DecoratedNonAdjacent.read(ok), "init");
	DecoratedNonAdjacent.write(ok, "after");
	assert.sameValue(DecoratedNonAdjacent.read(ok), "after");
	assert.compareArray(log, ["wrapped-get:init", "wrapped-set:after", "wrapped-get:after"]);
	assert.sameValue(DecoratedNonAdjacent.callM(ok), "m");
}

// 7. Static non-adjacent private getter/setter (ordinary and decorated) and one-sided accessors.
{
	let sv = 1;
	class StaticOrdinary {
		static get #x() { return sv; }
		static #m() { return 2; }
		static set #x(v) { sv = v; }
		static accessor #a = 10;
		static check() {
			const before = this.#x;
			this.#x = 3;
			const after = this.#x;
			const a0 = this.#a;
			this.#a = 20;
			return [before, after, this.#m(), a0, this.#a];
		}
	}
	assert.compareArray(StaticOrdinary.check(), [1, 3, 2, 10, 20]);

	let dv = "a";
	@((c) => c)
	class StaticDecorated {
		@((fn) => function (v) { fn.call(this, v + "!"); })
		static set #x(v) { dv = v; }
		static #m() { return "m"; }
		@((fn) => function () { return "[" + fn.call(this) + "]"; })
		static get #x() { return dv; }
		static check() {
			this.#x = "b";
			assert.sameValue(this.#x, "[b!]");
			assert.sameValue(this.#m(), "m");
		}
	}
	StaticDecorated.check();

	class Base {
		constructor(o) { return o; }
	}
	class GetterOnly extends Base {
		get #g() { return 42; }
		static read(o) { return o.#g; }
		static write(o, v) { o.#g = v; }
	}
	class SetterOnly extends Base {
		#val = 0;
		set #s(v) { this.#val = v; }
		static read(o) { return o.#s; }
		static write(o, v) { o.#s = v; }
		static getVal(o) { return o.#val; }
	}

	let gCalls = 0;
	const gp = new Proxy({}, {
		isExtensible(t) {
			gCalls++;
			return Reflect.isExtensible(t);
		},
	});
	new GetterOnly(gp);
	assert.sameValue(gCalls, 1);
	assert.sameValue(GetterOnly.read(gp), 42);
	assertThrows(TypeError, () => GetterOnly.write(gp, 1));
	assertThrows(TypeError, () => new GetterOnly(gp));
	assert.sameValue(gCalls, 2);

	let sCalls = 0;
	const sp = new Proxy({}, {
		isExtensible(t) {
			sCalls++;
			return Reflect.isExtensible(t);
		},
	});
	new SetterOnly(sp);
	assert.sameValue(sCalls, 2);
	SetterOnly.write(sp, 99);
	assert.sameValue(SetterOnly.getVal(sp), 99);
	assertThrows(TypeError, () => SetterOnly.read(sp));
	assertThrows(TypeError, () => new SetterOnly(sp));
	assert.sameValue(sCalls, 3);
}

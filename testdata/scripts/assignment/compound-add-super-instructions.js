// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "compound property/index add super-instructions and consecutive store fusion"
---*/

var isStrict = (function() { return this === undefined; })();

// 1. OpAddProp: CacheOwnNum, CacheOwn, consecutive fusion, NaN, -0, strings, BigInt.
(function() {
	var o = { a: 1, b: 2, c: 3, d: 4 };
	var j;
	for (j = 0; j < 5; j++) {
		o.a += j;
		o.b += j;
		o.c += j;
		o.d += j;
	}
	assert.sameValue(o.a, 11);
	assert.sameValue(o.b, 12);
	assert.sameValue(o.c, 13);
	assert.sameValue(o.d, 14);

	// CacheOwn (mixed string/number properties).
	var m = { s: "hi", n: 10, b: 2n };
	var dx = 5;
	var suf = "!";
	var bi = 3n;
	for (j = 0; j < 3; j++) {
		m.n += dx;
		m.s += suf;
		m.b += bi;
	}
	assert.sameValue(m.n, 25);
	assert.sameValue(m.s, "hi!!!");
	assert.sameValue(m.b, 11n);

	// NaN and -0.
	var z = { x: -0, y: 1 };
	var negZero = -0;
	var nanVal = NaN;
	z.x += negZero;
	z.y += nanVal;
	assert.sameValue(Object.is(z.x, -0), true);
	assert.sameValue(Number.isNaN(z.y), true);

	// BigInt + Number throws TypeError.
	assert.throws(TypeError, function() {
		var bad = { x: 1n };
		var k = 1;
		bad.x += k;
	});
})();

// 2. OpAddProp: prototype shadowing, getters/setters, frozen/non-writable, Proxy, null receiver.
(function() {
	var proto = { x: 10 };
	var child = Object.create(proto);
	var step = 5;
	for (var i = 0; i < 3; i++) {
		child.x += step;
	}
	assert.sameValue(child.x, 25);
	assert.sameValue(proto.x, 10);

	var log = [];
	var acc = {
		_v: 1,
		get x() { log.push("get"); return this._v; },
		set x(v) { log.push("set:" + v); this._v = v; }
	};
	var delta = 4;
	acc.x += delta;
	acc.x += delta;
	assert.sameValue(acc._v, 9);
	assert.compareArray(log, ["get", "set:5", "get", "set:9"]);

	var frozen = Object.freeze({ a: 1, b: 2 });
	var inc = 3;
	if (isStrict) {
		assert.throws(TypeError, function() { frozen.a += inc; });
	} else {
		frozen.a += inc;
		frozen.b += inc;
		assert.sameValue(frozen.a, 1);
		assert.sameValue(frozen.b, 2);
	}

	var proxyLog = [];
	var target = { x: 2 };
	var p = new Proxy(target, {
		get(t, k) { proxyLog.push("g:" + String(k)); return t[k]; },
		set(t, k, v) { proxyLog.push("s:" + String(k) + "=" + v); t[k] = v; return true; }
	});
	p.x += inc;
	assert.sameValue(target.x, 5);
	assert.compareArray(proxyLog, ["g:x", "s:x=5"]);

	assert.throws(TypeError, function() {
		var u = null;
		u.x += inc;
	});

	// Captured RHS modified by getter must see the updated value.
	var cap = 10;
	var mod = {
		_v: 1,
		get x() { cap = 20; return this._v; },
		set x(v) { this._v = v; }
	};
	mod.x += cap;
	assert.sameValue(mod._v, 21);
})();

// 3. OpAddIndexInt & OpAddIndex: packed ints (with overflow), packed floats, boxed, holes, shared, TypedArray, OOB.
(function() {
	// Packed ints -> overflow to float64.
	var pi = [0, 1, 2147483646];
	var one = 1;
	var two = 2;
	pi[0] += one;
	pi[1] += one;
	pi[2] += two;
	assert.compareArray(pi, [1, 2, 2147483648]);

	// Packed float64.
	var pf = [0.5, 1.5, 2.5];
	var half = 0.5;
	for (var i = 0; i < 3; i++) {
		pf[0] += half;
		pf[1] += half;
		pf[2] += half;
	}
	assert.compareArray(pf, [2, 3, 4]);

	// Boxed array + hole + OOB.
	var bx = [];
	bx[0] = 1;
	bx[1] = 2;
	bx[2] = "a";
	bx[4] = 10;
	var inc = 3;
	bx[0] += inc;
	bx[1] += inc;
	bx[2] += inc;
	bx[3] += inc;
	bx[4] += inc;
	assert.sameValue(bx[0], 4);
	assert.sameValue(bx[1], 5);
	assert.sameValue(bx[2], "a3");
	assert.sameValue(Number.isNaN(bx[3]), true);
	assert.sameValue(bx[4], 13);

	// Shared constant array literals must copy-on-write, not mutate template.
	function mutateShared(d) {
		var a = [1, 2, 3];
		a[0] += d;
		a[1] += d;
		return a;
	}
	assert.compareArray(mutateShared(5), [6, 7, 3]);
	assert.compareArray(mutateShared(10), [11, 12, 3]);

	// TypedArray.
	var ta = new Int32Array([10, 20, 30]);
	var step = 7;
	ta[0] += step;
	ta[1] += step;
	ta[2] += step;
	assert.compareArray(Array.from(ta), [17, 27, 37]);

	// Computed index OpAddIndex: key toString() called once, key == rhs aliasing.
	var arr = [10, 20, 30];
	for (var k = 0; k < 3; k++) {
		arr[k] += k;
	}
	assert.compareArray(arr, [10, 21, 32]);

	var keyCalls = 0;
	var keyObj = { toString() { keyCalls++; return "1"; } };
	arr[keyObj] += step;
	assert.sameValue(keyCalls, 1);
	assert.sameValue(arr[1], 28);
})();

// 4. Consecutive OpSetProp and OpSetIndexInt store fusion.
(function() {
	var o = { a: 1, b: "x", c: 3, d: 4 };
	for (var j = 0; j < 4; j++) {
		o.a = j;
		o.b = j;
		o.c = j;
		o.d = j;
	}
	assert.sameValue(o.a, 3);
	assert.sameValue(o.b, 3);
	assert.sameValue(o.c, 3);
	assert.sameValue(o.d, 3);

	// Second property is a setter.
	var setterHit = 0;
	var o2 = {
		a: 1,
		set b(v) { setterHit = v; }
	};
	var val = 42;
	o2.a = val;
	o2.b = val;
	assert.sameValue(o2.a, 42);
	assert.sameValue(setterHit, 42);

	// Consecutive OpSetIndexInt on boxed, packed ints, packed floats, and hole.
	var a = [];
	for (var i = 0; i < 4; i++) a[i] = i;
	for (var j = 0; j < 3; j++) {
		a[0] = j;
		a[1] = j;
		a[2] = j;
		a[3] = j;
	}
	assert.compareArray(a, [2, 2, 2, 2]);

	var p = [1, 2, 3];
	var big = 2147483648;
	p[0] = 9;
	p[1] = big;
	assert.compareArray(p, [9, 2147483648, 3]);
})();

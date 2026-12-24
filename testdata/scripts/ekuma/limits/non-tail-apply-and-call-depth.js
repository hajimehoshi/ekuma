// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Non-tail calls through Function.prototype.apply and Function.prototype.call do not re-enter the Go stack"
---*/

// 1. Deep non-tail recursive Function.prototype.apply (depth 512 and 1000).
function deepApply(n) {
	if (n === 0) return 0;
	return 1 + deepApply.apply(null, [n - 1]);
}
assert.sameValue(deepApply(512), 512, "deepApply(512)");
assert.sameValue(deepApply(1000), 1000, "deepApply(1000)");

// 2. Deep non-tail recursive dynamic Function.prototype.call (bypassing OpCallCall) and Reflect.apply.
const dynCall = Function.prototype.call;
function deepDynCall(n) {
	if (n === 0) return 0;
	return 1 + dynCall.call(deepDynCall, null, n - 1);
}
assert.sameValue(deepDynCall(600), 600, "deepDynCall(600)");

const callHolder = { fn: Function.prototype.call };
function deepPropCall(n) {
	if (n === 0) return 0;
	return 1 + callHolder.fn.apply(deepPropCall, [null, n - 1]);
}
assert.sameValue(deepPropCall(600), 600, "deepPropCall(600)");

// 3. apply with null/undefined, plain dense arrays, sparse arrays/holes, TypedArrays,
// and generic array-like objects with getters triggering re-entrant JS and allocations.
function collect() {
	let out = [this && this.tag];
	for (let i = 0; i < arguments.length; i++) {
		out.push(arguments[i]);
	}
	return out.join(",");
}
const ctx = { tag: "T" };
assert.sameValue(collect.apply(ctx), "T", "apply no argArray");
assert.sameValue(collect.apply(ctx, null), "T", "apply null");
assert.sameValue(collect.apply(ctx, undefined), "T", "apply undefined");
assert.sameValue(collect.apply(ctx, [1, 2, 3]), "T,1,2,3", "apply dense array");

const sparse = new Array(3);
sparse[1] = 20;
assert.sameValue(collect.apply(ctx, sparse), "T,,20,", "apply sparse array with holes");

const ta = new Int32Array([4, 5, 6]);
assert.sameValue(collect.apply(ctx, ta), "T,4,5,6", "apply TypedArray");

let getterCalls = 0;
const arrayLike = {
	get length() {
		getterCalls++;
		return 3;
	},
	get 0() {
		getterCalls++;
		// Re-entrant JS and allocation during argument unpacking.
		const tmp = new Array(64).fill(getterCalls);
		return deepApply(20) + tmp.length - 64;
	},
	1: "mid",
	get 2() {
		getterCalls++;
		return deepDynCall(20);
	},
};
assert.sameValue(collect.apply(ctx, arrayLike), "T,20,mid,20", "apply array-like with re-entrant getters");
assert.sameValue(getterCalls, 3, "array-like getters called once each");

// 4. Chained apply / call / Reflect.apply (aliasing at curFr.top()).
function sum3(a, b, c) {
	return (this ? this.base : 0) + a + b + c;
}
assert.sameValue(
	Function.prototype.apply.apply(sum3, [{ base: 100 }, [1, 2, 3]]),
	106,
	"apply.apply"
);
assert.sameValue(
	Function.prototype.call.apply(sum3, [{ base: 200 }, 4, 5, 6]),
	215,
	"call.apply"
);
assert.sameValue(
	Function.prototype.apply.call(sum3, { base: 300 }, [7, 8, 9]),
	324,
	"apply.call"
);

// 5. Cross-realm error types for apply / call.
const other = $262.createRealm().global;
const otherApply = other.Function.prototype.apply;
const otherCall = other.Function.prototype.call;

assert.throws(other.TypeError, () => otherApply.call(42, null, []), "cross-realm apply non-callable");
assert.throws(other.TypeError, () => otherApply.call(sum3, null, 123), "cross-realm apply non-object argArray");
assert.throws(other.TypeError, () => otherCall.call(42, null, 1), "cross-realm call non-callable");

const tooBig = new other.Array((1 << 24) + 1);
assert.throws(other.RangeError, () => otherApply.call(sum3, null, tooBig), "cross-realm apply MaxCallArgs");

// 6. Compound-add (ret < 0) and exception unwinding through deep apply chains.
const box = {
	v: 10,
	get x() {
		return deepApply.apply(null, [500]);
	},
	set x(val) {
		this.v = val;
	},
};
box.x += 7;
assert.sameValue(box.v, 507, "compound-add with deep apply inside getter");

const directApplyGetterObj = { v: 0 };
Object.defineProperty(directApplyGetterObj, "x", {
	get: Function.prototype.apply.bind(function() { return 41; }),
	set(val) { this.v = val; },
});
directApplyGetterObj.x += 1;
assert.sameValue(directApplyGetterObj.v, 42, "compound-add with bound apply getter");

function deepThrow(n) {
	if (n === 0) throw new Error("deep-boom");
	return 1 + deepThrow.apply(null, [n - 1]);
}
let thrown = null;
try {
	deepThrow(550);
} catch (e) {
	thrown = e;
}
assert.sameValue(thrown instanceof Error, true, "deepThrow caught Error");
assert.sameValue(thrown.message, "deep-boom", "deepThrow message");

// 7. Exceeding maxFrames (10000) still throws RangeError cleanly.
let overflowDepth = 0;
function infApply(n) {
	overflowDepth++;
	return 1 + infApply.apply(null, [n + 1]);
}
let overflowErr = null;
try {
	infApply(0);
} catch (e) {
	overflowErr = e;
}
assert.sameValue(overflowErr instanceof RangeError, true, "infApply throws RangeError");
assert.sameValue(overflowDepth > 400, true, "infApply exceeds Go MaxEngineDepth: " + overflowDepth);
assert.sameValue(overflowDepth < 10000, true, "infApply stops below maxFrames: " + overflowDepth);

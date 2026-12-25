// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a strict tail call of a function of another realm creates the argument array of a proxy and the errors in that realm, or in the realm of the call method that it goes through"
---*/

const realmB = $262.createRealm().global;
const realmC = $262.createRealm().global;

// Strict tail call from realm B into a Proxy: PrepareForTailCall keeps realm B
// active until Call pushes a new context, so the apply trap's argArray is created in realm B.
{
	const tailCallProxy = realmB.eval('(function tailCallProxy(p) { "use strict"; return p(1, 2); })');
	let seenArgs;
	const p = new realmB.Proxy(function() {}, {
		apply(target, thisArg, argArray) {
			seenArgs = argArray;
			return argArray.length;
		},
	});
	assert.sameValue(tailCallProxy(p), 2, "proxy tail call return");
	assert.sameValue(Object.getPrototypeOf(seenArgs), realmB.Array.prototype, "proxy argArray uses tail-caller realm B Array.prototype");
	assert.sameValue(seenArgs instanceof realmB.Array, true, "proxy argArray is an instance of realmB.Array");
	assert.sameValue(seenArgs instanceof Array, false, "proxy argArray does not use outer caller realm A Array");
}

// Strict tail call from realm B into a revoked Proxy: TypeError comes from realm B.
{
	const tailCallProxy = realmB.eval('(function tailCallProxy(p) { "use strict"; return p(); })');
	const rev = realmB.Proxy.revocable(function() {}, {});
	rev.revoke();
	let caught;
	try {
		tailCallProxy(rev.proxy);
	} catch (e) {
		caught = e;
	}
	assert.sameValue(caught instanceof realmB.TypeError, true, "revoked proxy throws tail-caller realm B TypeError");
	assert.sameValue(caught instanceof TypeError, false, "revoked proxy does not throw outer caller realm A TypeError");
}

// Strict tail call from realm B through realm C's Function.prototype.call:
// the built-in pushes realm C, so Proxy argArray, revoked Proxy TypeError, and
// non-callable TypeError all use realm C.
{
	const tailCallVia = realmB.eval('(function tailCallVia(callFn, target) { "use strict"; return callFn.call(target, null, 1, 2); })');
	const callC = realmC.Function.prototype.call;

	let seenArgs;
	const p = new realmB.Proxy(function() {}, {
		apply(target, thisArg, argArray) {
			seenArgs = argArray;
			return argArray.length;
		},
	});
	assert.sameValue(tailCallVia(callC, p), 2, "realmC call.call(proxy) return");
	assert.sameValue(Object.getPrototypeOf(seenArgs), realmC.Array.prototype, "realmC call.call(proxy) argArray uses realmC.Array.prototype");
	assert.sameValue(seenArgs instanceof realmC.Array, true, "realmC call.call(proxy) argArray is realmC.Array");
	assert.sameValue(seenArgs instanceof realmB.Array, false, "realmC call.call(proxy) argArray is not realmB.Array");

	const rev = realmB.Proxy.revocable(function() {}, {});
	rev.revoke();
	let caughtRevoked;
	try {
		tailCallVia(callC, rev.proxy);
	} catch (e) {
		caughtRevoked = e;
	}
	assert.sameValue(caughtRevoked instanceof realmC.TypeError, true, "realmC call.call(revokedProxy) throws realmC.TypeError");
	assert.sameValue(caughtRevoked instanceof realmB.TypeError, false, "realmC call.call(revokedProxy) does not throw realmB.TypeError");
	assert.sameValue(caughtRevoked instanceof TypeError, false, "realmC call.call(revokedProxy) does not throw realmA.TypeError");

	let caughtNonCallable;
	try {
		tailCallVia(callC, 123);
	} catch (e) {
		caughtNonCallable = e;
	}
	assert.sameValue(caughtNonCallable instanceof realmC.TypeError, true, "realmC call.call(123) throws realmC.TypeError");
	assert.sameValue(caughtNonCallable instanceof realmB.TypeError, false, "realmC call.call(123) does not throw realmB.TypeError");
	assert.sameValue(caughtNonCallable instanceof TypeError, false, "realmC call.call(123) does not throw realmA.TypeError");
}

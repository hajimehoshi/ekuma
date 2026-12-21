// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Promise.any calls the custom reject even when an unrelated resolve has settled"
flags: [async]
---*/

function check(settleFirst) {
	let foreignResolve;
	new Promise(resolve => { foreignResolve = resolve; });
	let reason;
	function C(executor) {
		executor(foreignResolve, error => { reason = error; });
	}
	C.resolve = value => Promise.resolve(value);

	if (settleFirst) {
		foreignResolve("done");
		Promise.any.call(C, [Promise.reject("a"), Promise.reject("b")]);
	} else {
		const a = Promise.withResolvers();
		const b = Promise.withResolvers();
		Promise.any.call(C, [a.promise, b.promise]);
		foreignResolve("unrelated");
		a.reject("a");
		b.reject("b");
	}
	return Promise.resolve().then(() => {
		assert.sameValue(reason instanceof AggregateError, true);
		assert.compareArray(reason.errors, ["a", "b"]);
	});
}
Promise.all([check(true), check(false)]).then(() => $DONE(), $DONE);

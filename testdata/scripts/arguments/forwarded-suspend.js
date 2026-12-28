// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Non-strict generator, async, and async generator functions preserve mapped forwarded arguments across yield and await"
flags: [async]
---*/

// 1. Sloppy generator with materialized OpApplyFwd keeps mapped arguments across yield.
{
	let saved;
	const target = {
		apply(thisArg, args) {
			saved = args;
			return args[0];
		}
	};
	function* genApply(a) {
		target.apply(null, arguments);
		yield 1;
		return saved[0];
	}
	const g = genApply("alpha");
	assert.sameValue(g.next().value, 1);
	assert.sameValue(saved[0], "alpha");
	saved[0] = "beta";
	const r = g.next();
	assert.sameValue(r.value, "beta");
	assert.sameValue(r.done, true);
}

// 2. Sloppy generator with non-materialized OpApplyFwd across multiple yields keeps extra args.
{
	function collect() {
		return Array.prototype.join.call(arguments, ",");
	}
	function* genMultiFwd(a) {
		const first = collect.apply(null, arguments);
		yield first;
		const second = collect.apply(null, arguments);
		return second;
	}
	const g = genMultiFwd("x", "y", "z");
	assert.sameValue(g.next().value, "x,y,z");
	const r = g.next();
	assert.sameValue(r.value, "x,y,z");
	assert.sameValue(r.done, true);
}

// 3. Sloppy generator with materialized OpCallFwd keeps mapped arguments across yield.
{
	const origIter = Array.prototype[Symbol.iterator];
	function capture(...items) {
		return items;
	}
	function* genCallFwd(a) {
		const first = capture(...arguments);
		yield first[0];
		const second = capture(...arguments);
		return second[0];
	}
	Array.prototype[Symbol.iterator] = function() {
		return origIter.call(this);
	};
	try {
		const g = genCallFwd("gamma");
		assert.sameValue(g.next().value, "gamma");
		const r = g.next();
		assert.sameValue(r.value, "gamma");
		assert.sameValue(r.done, true);
	} finally {
		Array.prototype[Symbol.iterator] = origIter;
	}
}

// 4. Generator with both arguments and rest parameter preserves extra arguments for rest.
{
	function* genArgsAndRest(a, ...rest) {
		const len = arguments.length;
		yield len;
		return rest.join(":");
	}
	const g = genArgsAndRest("p", "q", "r");
	assert.sameValue(g.next().value, 3);
	const r = g.next();
	assert.sameValue(r.value, "q:r");
	assert.sameValue(r.done, true);
}

// 5. Sloppy async function and async generator with materialized OpApplyFwd across await/yield.
(async () => {
	let savedAsync;
	const targetAsync = {
		apply(thisArg, args) {
			savedAsync = args;
		}
	};
	async function asyncApply(a) {
		targetAsync.apply(null, arguments);
		await Promise.resolve();
		return savedAsync[0];
	}
	const resAsync = await asyncApply("delta");
	assert.sameValue(resAsync, "delta");
	assert.sameValue(savedAsync[0], "delta");

	let savedAsyncGen;
	const targetAsyncGen = {
		apply(thisArg, args) {
			savedAsyncGen = args;
		}
	};
	async function* asyncGenApply(a) {
		targetAsyncGen.apply(null, arguments);
		await Promise.resolve();
		yield savedAsyncGen[0];
		return savedAsyncGen[0];
	}
	const ag = asyncGenApply("epsilon");
	const first = await ag.next();
	assert.sameValue(first.value, "epsilon");
	assert.sameValue(first.done, false);
	const second = await ag.next();
	assert.sameValue(second.value, "epsilon");
	assert.sameValue(second.done, true);
})().then($DONE, $DONE);

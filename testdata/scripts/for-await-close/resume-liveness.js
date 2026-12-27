// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Suspension register clearing preserves live state across yield*, for-await-of, try-finally, and TDZ"
flags: [async]
---*/

// 1. Live variable in catch/finally when resumed with throw/return.
function* tryFinallyGen() {
	let live = 10;
	let dead = { x: 1 };
	live += dead.x;
	let out = 0;
	try {
		live = yield live;
	} finally {
		out = live;
	}
	return out;
}

{
	const g = tryFinallyGen();
	assert.sameValue(g.next().value, 11);
	const r = g.return(99);
	assert.sameValue(r.value, 99);
	assert.sameValue(r.done, true);
}

// 2. Captured variable mutated while generator is suspended.
function* capturedGen() {
	let x = 1;
	const bump = () => { x += 5; };
	yield bump;
	return x;
}

{
	const g = capturedGen();
	const bump = g.next().value;
	bump();
	const r = g.next();
	assert.sameValue(r.value, 6);
	assert.sameValue(r.done, true);
}

// 3. yield* with throw and return delegation.
function* innerGen() {
	try {
		const a = yield 1;
		yield a + 10;
	} catch (e) {
		yield "caught:" + e;
	} finally {
		// keep finally reachable
	}
	return "done";
}

function* outerGen() {
	let prefix = "ok:";
	const res = yield* innerGen();
	return prefix + res;
}

{
	const g = outerGen();
	assert.sameValue(g.next().value, 1);
	assert.sameValue(g.throw("boom").value, "caught:boom");
	const end = g.next();
	assert.sameValue(end.value, "ok:done");
	assert.sameValue(end.done, true);
}

// 4. Async for-await-of preserving TDZ in destructuring header and outer loop target.
(async () => {
	let sawTDZ = false;
	try {
		for await (let [a = b, b] of [[undefined, 1]]) {
			void a;
		}
	} catch (e) {
		sawTDZ = e instanceof ReferenceError;
	}
	assert.sameValue(sawTDZ, true);

	let last = "init";
	for await (last of [1, 2, 3]) {
		// outer binding retains last value after loop
	}
	assert.sameValue(last, 3);
})().then(() => $DONE(), $DONE);

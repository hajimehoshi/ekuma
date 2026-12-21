// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Generators and async functions read the forwarded arguments by index"
flags: [async]
---*/

function* g0() { return [arguments[0], arguments[1], arguments[2]]; }
function* g1(a) { return [a, arguments[0], arguments[1], arguments[2]]; }
async function a0() { return [arguments[0], arguments[1]]; }
async function a1(a) { return [a, arguments[0], arguments[1]]; }
async function* ag0() { yield arguments[0]; yield arguments[1]; }

assert.compareArray(g0(10, 20).next().value, [10, 20, undefined]);
assert.compareArray(g1(1, 2, 3).next().value, [1, 1, 2, 3]);
(async () => {
	assert.compareArray(await a0(30, 40), [30, 40]);
	assert.compareArray(await a1(5, 6), [5, 5, 6]);
	const it = ag0(70, 80);
	assert.sameValue((await it.next()).value, 70);
	assert.sameValue((await it.next()).value, 80);
})().then(() => $DONE(), $DONE);

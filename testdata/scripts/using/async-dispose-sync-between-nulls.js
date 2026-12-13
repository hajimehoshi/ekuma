// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "DisposeResources sets hasAwaited on synthetic Await(undefined) before sync-dispose"
flags: [async]
---*/

var log = [];

async function withUsing() {
	await using a = null;
	using b = {
		[Symbol.dispose]() {
			log.push("sync-dispose");
		},
	};
	await using c = null;
	log.push("body-end");
}

function tickCounter(prefix) {
	return Promise.resolve().then(() => {
		log.push(prefix + ":1");
	}).then(() => {
		log.push(prefix + ":2");
	}).then(() => {
		log.push(prefix + ":3");
	});
}

var p1 = withUsing().then(() => {
	log.push("using-done");
});
var t1 = tickCounter("t1");

Promise.all([p1, t1]).then(() => {
	// c triggers 1 synthetic Await(undefined) before b; a must not trigger a second one.
	assert.sameValue(log.join(","), "body-end,sync-dispose,t1:1,using-done,t1:2,t1:3");

	log = [];
	var stack = new AsyncDisposableStack();
	stack.use(null);
	stack.use({
		[Symbol.dispose]() {
			log.push("stack-sync");
		},
	});
	stack.use(null);
	var p2 = stack.disposeAsync().then(() => {
		log.push("stack-done");
	});
	var t2 = tickCounter("t2");
	return Promise.all([p2, t2]);
}).then(() => {
	assert.sameValue(log.join(","), "stack-sync,t2:1,stack-done,t2:2,t2:3");
}).then(() => $DONE(), $DONE);

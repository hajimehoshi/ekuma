// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Promise.allSettled and allSettledKeyed observe thenables returned by custom resolve"
flags: [async]
---*/

const events = [];

function makeCustom(tag) {
	function C(executor) {
		executor(
			() => ({
				get then() {
					events.push(tag + ":get-then");
					return resolve => {
						events.push(tag + ":call-then");
						resolve(undefined);
					};
				},
			}),
			() => {}
		);
		return {};
	}
	C.resolve = x => x;
	return C;
}

const p1 = Promise.withResolvers();
const p2 = Promise.withResolvers();

Promise.allSettled.call(makeCustom("allSettled"), [p1.promise]);
Promise.allSettledKeyed.call(makeCustom("allSettledKeyed"), { a: p2.promise });

p1.resolve(1);
p2.reject(2);

Promise.resolve()
	.then(() => Promise.resolve())
	.then(() => {
		assert.compareArray(events, [
			"allSettled:get-then", "allSettledKeyed:get-then", "allSettled:call-then",
			"allSettledKeyed:call-then",
		]);
	})
	.then($DONE, $DONE);

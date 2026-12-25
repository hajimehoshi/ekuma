// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "an async generator handles each return that the constructor getter of the returned promise calls, and then the next request"
flags: [async]
---*/

async function* ag() {}
const g = ag();
const p = Promise.resolve();
let count = 0;
Object.defineProperty(p, "constructor", {
	get() {
		if (++count < 5000) g.return(p);
		throw 0;
	},
});
g.return(p).catch(() => {});
g.next().then((r) => {
	assert.sameValue(r.done, true);
	assert.sameValue(r.value, undefined);
	assert.sameValue(count, 5000);
}).then($DONE, $DONE);

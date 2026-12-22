// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "block variable that a callee assigns before it throws out of the block"
---*/

function assignedByClosure() {
	var get;
	try {
		for (let k in { a: 1 }) {
			let set = () => { k = 1; throw 2; };
			get = () => k;
			set();
		}
	} catch {}
	return get();
}

// The registers of a generator are apart from the stack.
function* assignedInGenerator() {
	var get;
	try {
		for (let k in { a: 1 }) {
			let set = () => { k = 3; throw 4; };
			get = () => k;
			yield;
			set();
		}
	} catch {}
	yield get();
}

assert.sameValue(assignedByClosure(), 1);
var g = assignedInGenerator();
g.next();
assert.sameValue(g.next().value, 3);

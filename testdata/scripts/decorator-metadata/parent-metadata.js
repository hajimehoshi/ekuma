// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "parent metadata"
flags: [noStrict]
---*/

// The parent metadata is read with Get once all elements are evaluated, before the
// first decorator applies. Objects become the prototype, null and undefined give a
// null prototype, and other primitive values throw a TypeError before any decorator runs.
var log = [];
function dec(name) {
	log.push("eval " + name);
	return (v, c) => { log.push(name + " " + Object.getPrototypeOf(c.metadata)?.p); };
}
class P {
	static get [Symbol.metadata]() { log.push("get " + (this === P)); return { p: 1 }; }
}
@dec("c")
class C extends P {
	@dec("f") f;
	[(log.push("key"), "k")]() {}
	@dec("m") m() {}
}
assert.compareArray(log, ["eval c", "eval f", "key", "eval m", "get true", "m 1", "f 1", "c 1"]);
for (var parent of [undefined, null]) {
	class Q { static [Symbol.metadata] = parent; }
	class R extends Q { @(() => {}) m() {} }
	assert.sameValue(Object.getPrototypeOf(R[Symbol.metadata]), null);
}
for (var parent of [1, "s", true, Symbol(), 1n]) {
	var called = false;
	let error;
	class Q { static [Symbol.metadata] = parent; }
	try {
		class R extends Q { @(() => { called = true; }) m() {} }
	} catch (e) {
		error = e;
	}
	assert.sameValue(error instanceof TypeError, true);
	assert.sameValue(called, false);
}
@(() => {}) class N extends null {}
assert.sameValue(Object.getPrototypeOf(N[Symbol.metadata]), null);

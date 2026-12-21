// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "An update of a global identifier in a warmed-up strict function reads and writes the global lexical binding that the has trap of a proxy on the global object's prototype declares"
flags: [noStrict, noRepeat]
noRepeatReason: "it declares a global lexical binding and replaces the prototype of the global object"
---*/

const events = [];
function step() { "use strict"; return counter++; }
globalThis.counter = 1;
step(); step(); delete globalThis.counter;
Object.setPrototypeOf(globalThis, new Proxy({counter: 10}, {
	has(o, k) {
		if (k === "counter") {
			events.push("has");
			if (events.length === 1) $262.evalScript("let counter = 20;");
		}
		return Reflect.has(o, k);
	},
	get(o, k, r) { events.push("get"); return Reflect.get(o, k, r); }
}));
events.push(step(), counter);
assert.compareArray(events, ["has", 20, 21]);

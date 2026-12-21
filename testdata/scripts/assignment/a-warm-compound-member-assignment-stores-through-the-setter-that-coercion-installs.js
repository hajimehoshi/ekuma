// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "A compound member assignment of a warmed-up function adds the right side read before coercion of the old value and stores through the setter of the prototype that the coercion installs"
flags: [noStrict]
---*/

const events = [];
const proto = {value: 1}, o = Object.create(proto);
function add(right, change) {
	if (change) {
		const left = {valueOf() {
			events.push(this === left ? "convert" : "receiver");
			right = 99;
			Object.setPrototypeOf(o, {set value(v) { events.push(this === o, v); }});
			return 10;
		}};
		Object.defineProperty(proto, "value", {get() {
			events.push(this === o ? "get" : "receiver");
			return left;
		}});
	}
	return [o.value += right, right];
}
add(2); add(3); delete o.value;
events.push(...add(5, true), Object.hasOwn(o, "value"));
assert.compareArray(events, ["get", "convert", true, 15, 15, 99, false]);

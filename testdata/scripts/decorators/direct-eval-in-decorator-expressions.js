// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Direct eval in a decorator expression sees the enclosing scope"
---*/

function withLocal() {
	let x = 10;
	@eval("x += 5, () => {}")
	class C {}
	return x;
}
const rSuper = ({
	m() {
		var r;
		class C {
			@eval("r = super.x, () => {}")
			n() {}
		}
		return r;
	},
	__proto__: { x: 99 }
}).m();
function WithCtor() {
	@eval("this.receiver = this, this.target = new.target, () => {}")
	class C {}
}
assert.sameValue(withLocal(), 15);
assert.sameValue(rSuper, 99);
const instance = new WithCtor();
assert.sameValue(instance.receiver, instance);
assert.sameValue(instance.target, WithCtor);

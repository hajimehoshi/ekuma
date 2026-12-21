// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Field definitions on objects returned by super respect prototype reads, extensibility and proxy traps"
---*/

class Base {
	constructor(o) { return o; }
}
class Plain extends Base {
	x = 1;
}
class WithEval extends Base {
	x = (eval(""), 1);
}
function readX(o) { return o.x; }

for (const Sub of [Plain, WithEval]) {
	for (let i = 0; i < 5; i++) {
		const o = {};
		new Sub(o);
		assert.sameValue(o.x, 1);
	}

	const proto = {};
	const child = Object.create(proto);
	for (let i = 0; i < 5; i++) {
		assert.sameValue(readX(child), undefined);
	}
	new Sub(proto);
	assert.sameValue(proto.x, 1);
	assert.sameValue(readX(child), 1);
	const sealed = Object.preventExtensions({});
	assert.throws(TypeError, () => new Sub(sealed));

	const log = [];
	new Sub(new Proxy({}, {
		defineProperty(target, key, desc) {
			log.push(key, desc.value);
			return Reflect.defineProperty(target, key, desc);
		},
	}));
	assert.compareArray(log, ["x", 1]);

	delete globalThis.x;
	new Sub(globalThis);
	assert.sameValue(globalThis.x, 1);
	delete globalThis.x;
}

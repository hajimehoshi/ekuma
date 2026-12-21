// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "invalid results and late initializers"
flags: [noStrict]
---*/

var saved;
for (const [ret, src] of [[1, "m() {}"], [{}, "f"], [1, "accessor a"], [{init: 1}, "accessor a"], [1, ""]]) {
	globalThis.r = () => ret;
	assert.throws(TypeError, () => eval(src ? "(class { @r " + src + " })" : "(@r class {})"));
}
class D { @((v, c) => { saved = c; }) m() {} }
assert.throws(TypeError, () => saved.addInitializer(() => {}));
assert.throws(TypeError, () => (class { @((v, c) => { c.addInitializer(1); }) m() {} }));

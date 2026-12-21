// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "this before and after super"
flags: [noStrict]
---*/

class B extends Object {
	constructor() {
		const f = () => this;
		assert.throws(ReferenceError, f);
		super();
		assert.sameValue(f(), this);
	}
}
new B();

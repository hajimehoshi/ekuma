// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Weak collections with the same object or symbol key keep independent entries"
flags: [noStrict]
---*/

[{}, Symbol("s")].forEach(function(k) {
	var m1 = new WeakMap(), m2 = new WeakMap(), s = new WeakSet();
	m1.set(k, 1);
	m2.set(k, 2);
	s.add(k);
	m1.delete(k);
	assert.sameValue(m1.has(k), false);
	assert.sameValue(m2.get(k), 2);
	assert.sameValue(s.has(k), true);
	s.delete(k);
	assert.sameValue(m2.get(k), 2);
	assert.sameValue(s.has(k), false);
});

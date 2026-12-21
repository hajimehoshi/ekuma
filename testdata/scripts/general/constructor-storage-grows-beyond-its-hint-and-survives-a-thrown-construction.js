// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "constructor storage grows beyond its hint and survives a thrown construction"
flags: [noStrict]
---*/

let escaped;
function C(n, fail) {
	for (let i = 0; i < n; i++) this["p" + i] = i;
	if (fail) { escaped = this; throw 1; }
}
function make(n, fail) { return new C(n, fail); }
make(4, false);
let large = make(40, false);
try { make(20, true); } catch (_) {}
let empty = make(0, false), small = make(1, false);
small.p0 = 100;
assert.sameValue(Object.keys(large).length, 40);
assert.sameValue(large.p39, 39);
assert.sameValue(Object.keys(escaped).length, 20);
assert.sameValue(escaped.p0, 0);
assert.sameValue(Object.keys(empty).length, 0);
assert.sameValue(small.p0, 100);

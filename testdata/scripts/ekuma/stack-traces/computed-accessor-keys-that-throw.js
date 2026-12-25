// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a computed key of a getter or an auto-accessor that throws shows the same line before and after many evaluations of the class"
---*/

function makeGetter(o) {
	class C {
		get [o.k]() { return 1; }
	}
	return C;
}
function makeAccessor(o) {
	class C {
		accessor [o.k] = 1;
	}
	return C;
}
const good = { k: "x" };
const bad = { get k() { throw new RangeError("bad key"); } };

function lineOf(fn, arg) {
	try {
		fn(arg);
	} catch (e) {
		const m = /:(\d+):/.exec(String(e.stack));
		return m ? Number(m[1]) : -1;
	}
	return -1;
}

const getterCold = lineOf(makeGetter, bad);
const accessorCold = lineOf(makeAccessor, bad);
for (let i = 0; i < 200; i++) {
	makeGetter(good);
	makeAccessor(good);
}
const getterWarm = lineOf(makeGetter, bad);
const accessorWarm = lineOf(makeAccessor, bad);

assert.sameValue(getterCold > 0, true);
assert.sameValue(getterWarm, getterCold);
assert.sameValue(accessorCold > 0, true);
assert.sameValue(accessorWarm, accessorCold);

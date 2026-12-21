// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Locale formatting detects cycles across realms and clears them on throw"
---*/

const r1 = $262.createRealm().global;
const r2 = $262.createRealm().global;
const format = r1.Array.prototype.toLocaleString;
const a = [null, "x"];
a[0] = a;
Object.setPrototypeOf(a, r2.Array.prototype);
assert.sameValue(format.call(a), ",x");

const b = [null, 1234.5];
b[0] = b;
Object.setPrototypeOf(b, r2.Array.prototype);
assert.sameValue(format.call(b, "de"), ",1.234,5");

const ta = new r1.Uint8Array([1, 2]);
const cyc = [ta, "end"];
Object.setPrototypeOf(cyc, r2.Array.prototype);
r1.Number.prototype.toLocaleString = function() {
	if (this.valueOf() === 1) {
		assert.sameValue(r2.Array.prototype.toLocaleString.call(cyc), "");
		assert.sameValue(r2.Uint8Array.prototype.toLocaleString.call(ta), "");
		return "|";
	}
	return "two";
};
assert.sameValue(format.call(cyc), "|,two,end");

let shouldThrow = true;
const error = new Error();
const bomb = {
	toLocaleString() {
		if (shouldThrow) throw error;
		return "ok-locale";
	},
};
const outer = [null, "z"];
const inner = [outer, bomb];
outer[0] = inner;
Object.setPrototypeOf(outer, r1.Array.prototype);
Object.setPrototypeOf(inner, r2.Array.prototype);
let caught;
try {
	format.call(outer);
} catch (e) {
	caught = e;
}
assert.sameValue(caught, error);
shouldThrow = false;
assert.sameValue(format.call(outer), ",ok-locale,z");

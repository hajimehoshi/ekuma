// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "objects that lose properties to delete read, write and list the others correctly, at sites that saw other objects before"
---*/

function read(o) {
	return [o.a, o.b, o.c, o.d];
}
function write(o, v) {
	o.c = v;
}

for (let round = 0; round < 3; round++) {
	const o = { a: 1, b: 2, c: 3, d: 4 };
	assert.compareArray(read(o), [1, 2, 3, 4]);
	delete o.b;
	assert.compareArray(read(o), [1, undefined, 3, 4]);
	write(o, 30);
	assert.compareArray(read(o), [1, undefined, 30, 4]);
	delete o.d;
	assert.compareArray(read(o), [1, undefined, 30, undefined]);
	o.b = 5;
	assert.compareArray(Object.keys(o), ["a", "c", "b"]);
	assert.compareArray(read(o), [1, 5, 30, undefined]);
}

// Another property deleted from an object like the ones above.
const other = { a: 1, b: 2, c: 3, d: 4 };
delete other.c;
assert.compareArray(read(other), [1, 2, undefined, 4]);
assert.compareArray(Object.keys(other), ["a", "b", "d"]);

// An object made with the properties that remain after a deletion.
assert.compareArray(read({ a: 7, c: 8 }), [7, undefined, 8, undefined]);

const accessor = {
	x: 1,
	get y() {
		return this.x + 1;
	},
	z: 3,
};
delete accessor.x;
assert.sameValue(accessor.y, NaN);
assert.sameValue(accessor.z, 3);

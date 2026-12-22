// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "SkipHoles handles plain array-like objects and prototypes with indexed properties"
---*/

{
	// Sparse array concat with an indexed property on a custom prototype.
	const pos = 2000;
	const proto = [];
	proto[123] = "from-proto";
	const a = new Array(pos);
	Object.setPrototypeOf(a, proto);
	a.push("tail");
	a[124] = "own";

	const c = a.concat(["end"]);
	assert.sameValue(c.length, pos + 2);
	assert.sameValue(122 in c, false);
	assert.sameValue(c[123], "from-proto");
	assert.sameValue(c[124], "own");
	assert.sameValue(pos - 1 in c, false);
	assert.sameValue(c[pos], "tail");
	assert.sameValue(c[pos + 1], "end");

	// Shadowed prototype index uses the own value.
	a[123] = "shadow";
	const c2 = a.concat(["end"]);
	assert.sameValue(c2[123], "shadow");
	assert.sameValue(c2[pos], "tail");

	// Sparse index on the prototype itself.
	Object.defineProperty(proto, 1500, {
		value: "proto-sparse",
		enumerable: true,
		configurable: true,
		writable: true,
	});
	const c3 = a.concat(["end"]);
	assert.sameValue(c3[1500], "proto-sparse");
	assert.sameValue(c3[pos], "tail");
}

{
	// Array.prototype.sort on a plain array-like with sparse holes.
	const obj = { length: 2000, 0: 3, 1: 1, 1500: 2 };
	const res = Array.prototype.sort.call(obj);
	assert.sameValue(res, obj);
	assert.sameValue(obj.length, 2000);
	assert.sameValue(obj[0], 1);
	assert.sameValue(obj[1], 2);
	assert.sameValue(obj[2], 3);
	assert.sameValue(1500 in obj, false);
}

{
	// Backward hole skipping on a plain array-like and on a sparse array with prototype indices.
	const obj = { length: 2000, 5: "hit" };
	assert.sameValue(Array.prototype.lastIndexOf.call(obj, "hit"), 5);
	assert.sameValue(Array.prototype.lastIndexOf.call(obj, "miss"), -1);

	const proto = [];
	proto[7] = "p-dense";
	Object.defineProperty(proto, 1500, {
		value: "p-sparse",
		enumerable: true,
		configurable: true,
		writable: true,
	});
	const arr = new Array(2000);
	Object.setPrototypeOf(arr, proto);
	assert.sameValue(arr.lastIndexOf("p-sparse"), 1500);
	assert.sameValue(arr.lastIndexOf("p-dense"), 7);
	assert.sameValue(arr.lastIndexOf("absent"), -1);
}

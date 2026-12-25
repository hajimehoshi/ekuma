// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "new TypedArray and TypedArray.from read holes through Array.prototype and call its replaced iterator method"
---*/

{
	const holey = [1, , 3];
	Array.prototype[1] = 42;
	try {
		const a = new Int32Array(holey);
		const b = Int32Array.from(holey);
		assert.sameValue(a[1], 42);
		assert.sameValue(b[1], 42);
	} finally {
		delete Array.prototype[1];
	}
}

{
	const origIter = Array.prototype[Symbol.iterator];
	Array.prototype[Symbol.iterator] = function* () { yield 7; yield 8; };
	try {
		const a = new Int32Array([1, 2, 3]);
		const b = Int32Array.from([1, 2, 3]);
		assert.compareArray(a, [7, 8]);
		assert.compareArray(b, [7, 8]);
	} finally {
		Array.prototype[Symbol.iterator] = origIter;
	}
}

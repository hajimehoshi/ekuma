// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.prototype.concat length limits, TypeError vs RangeError, and species/spreadable ordering"
---*/

// n + l > 2^53 - 1 throws TypeError, not RangeError.
{
	const huge = {
		[Symbol.isConcatSpreadable]: true,
		length: Number.MAX_SAFE_INTEGER,
	};
	assert.throws(TypeError, () => [1].concat(huge));
}

// Plain Array concat exceeding 2^32 - 1 throws RangeError on length assignment.
{
	const half = new Array(0x80000000);
	assert.throws(RangeError, () => half.concat(half));
}

// Non-Array species constructor allows combined length > 2^32 - 1 up to 2^53 - 1.
{
	class CustomResult {
		constructor(len) {
			this.length = len;
		}
	}
	const half = new Array(0x80000000);
	half.constructor = {
		[Symbol.species]: CustomResult,
	};
	const res = half.concat(half);
	assert.sameValue(res instanceof CustomResult, true);
	assert.sameValue(res.length, 0x100000000);
}

// Symbol.isConcatSpreadable defined on Array.prototype is still consulted for plain dense arrays.
{
	let calls = 0;
	Object.defineProperty(Array.prototype, Symbol.isConcatSpreadable, {
		configurable: true,
		get() {
			calls++;
			return false;
		},
	});
	try {
		const a = [1, 2];
		const b = [3, 4];
		const res = a.concat(b);
		assert.sameValue(calls, 2);
		assert.sameValue(res.length, 2);
		assert.sameValue(res[0], a);
		assert.sameValue(res[1], b);
	} finally {
		delete Array.prototype[Symbol.isConcatSpreadable];
	}
}

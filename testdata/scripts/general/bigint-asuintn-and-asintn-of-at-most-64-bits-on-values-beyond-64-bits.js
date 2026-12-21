// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "BigInt.asUintN and asIntN of at most 64 bits on values beyond 64 bits"
flags: [noStrict]
---*/

function check(x, unsigned, signed) {
	const bits = [1, 32, 63, 64];
	for (let i = 0; i < bits.length; i++) {
		assert.sameValue(BigInt.asUintN(bits[i], x), unsigned[i]);
		assert.sameValue(BigInt.asIntN(bits[i], x), signed[i]);
	}
}
check(2n ** 64n + 5n, [1n, 5n, 5n, 5n], [-1n, 5n, 5n, 5n]);
check(-(2n ** 64n) - 5n, [1n, 4294967291n, 9223372036854775803n, 18446744073709551611n], [-1n, -5n, -5n, -5n]);
check(2n ** 100n - 1n, [1n, 4294967295n, 9223372036854775807n, 18446744073709551615n], [-1n, -1n, -1n, -1n]);
check(-(2n ** 70n) + 3n, [1n, 3n, 3n, 3n], [-1n, 3n, 3n, 3n]);

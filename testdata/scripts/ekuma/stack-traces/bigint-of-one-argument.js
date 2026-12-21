// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "BigInt called with one argument of each kind"
---*/

assert.sameValue(BigInt(5), 5n);
assert.sameValue(BigInt(-0), 0n);
assert.sameValue(BigInt(-(2 ** 63)), -9223372036854775808n);
assert.sameValue(BigInt(2 ** 63), 9223372036854775808n);
assert.sameValue(BigInt(2 ** 64), 18446744073709551616n);
assert.sameValue(BigInt("12"), 12n);
assert.sameValue(BigInt(true), 1n);
assert.sameValue(BigInt(10n), 10n);
for (var x of [1.5, NaN, Infinity, -Infinity]) {
  assert.throws(RangeError, () => BigInt(x));
}
assert.throws(TypeError, () => new BigInt(1));

// A conversion that runs code runs inside BigInt.
var line;
try {
  BigInt({ valueOf() { throw new Error("m"); } });
} catch (e) {
  line = e.stack.split("\n")[2];
}
assert.sameValue(line, "    at BigInt (<anonymous>)");

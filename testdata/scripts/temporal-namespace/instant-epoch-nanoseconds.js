// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Temporal.Instant preserves nanoseconds across signed 64-bit boundaries and rejects out-of-range instants"
---*/

for (const ns of [
	0n, 1n, -1n, 1700000000123456789n,
	-(1n << 63n), (1n << 63n) - 1n, 1n << 63n, -(1n << 63n) - 1n,
	8640000000000000000000n, -8640000000000000000000n,
]) {
	assert.sameValue(new Temporal.Instant(ns).epochNanoseconds, ns);
	assert.sameValue(Temporal.Instant.fromEpochNanoseconds(ns).epochNanoseconds, ns);
}
for (const ns of [8640000000000000000001n, -8640000000000000000001n, 1n << 128n]) {
	assert.throws(RangeError, () => Temporal.Instant.fromEpochNanoseconds(ns));
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "exponent selection rounds the absolute value under directional rounding"
---*/

const format = (notation, roundingMode) => new Intl.NumberFormat("en", {
	notation, roundingMode, maximumFractionDigits: 0,
});

// Node v26.8.1 formats -9.9 here as -1E1. ECMA-402 (2026), 16.5.13,
// rounds the absolute value to choose the exponent. Revisit the expected
// result if the published ComputeExponent algorithm changes.
const scientific = format("scientific", "floor");
assert.sameValue(scientific.format(-9.9), "-10E0");
assert.sameValue(format("scientific", "ceil").format(-9.6), "-0E1");
assert.sameValue(format("scientific", "halfFloor").format(-9.5), "-10E0");
assert.sameValue(format("scientific", "halfCeil").format(-9.5), "-1E1");
assert.sameValue(format("engineering", "floor").format(-999.5), "-1,000E0");

const compact = new Intl.NumberFormat("en", {notation: "compact", roundingMode: "floor"});
assert.sameValue(compact.format(-999999), "-1000K");
assert.sameValue(compact.format(-999.5), "-1000");

const parts = scientific.formatToParts(-9.9);
assert.sameValue(parts.find(p => p.type === "integer").value, "10");
assert.sameValue(parts.find(p => p.type === "exponentInteger").value, "0");
assert.sameValue(scientific.formatRange(-9.9, -9.9), "~-10E0");

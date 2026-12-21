// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Scientific notation and non-finite values select the expected unit and currency forms"
---*/

const meters = {style: "unit", unit: "meter", unitDisplay: "long"};
const scientific = new Intl.NumberFormat("ru", {...meters, notation: "scientific"});
assert.sameValue(scientific.format(1000), "1E3 метров");
assert.sameValue(scientific.format(0.002), "2E-3 метра");
assert.sameValue(new Intl.NumberFormat("ru", meters).format(Infinity), "∞ метра");
const dollars = new Intl.NumberFormat("fr", {style: "currency", currency: "USD", currencyDisplay: "name"});
assert.sameValue(dollars.format(NaN), "NaN dollars des États-Unis");

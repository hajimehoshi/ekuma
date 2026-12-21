// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Compact patterns handle percentages, negative subpatterns and large magnitudes"
---*/

const percent = new Intl.NumberFormat("de", {style: "percent", notation: "compact"});
assert.sameValue(percent.format(12345), "1,2\u00a0Mio.\u00a0%");
assert.sameValue(percent.format(1.5), "150\u00a0%");
const swahili = new Intl.NumberFormat("sw", {notation: "compact"});
assert.sameValue(swahili.format(12345), "elfu\u00a012");
assert.sameValue(swahili.format(-12345), "elfu\u00a0-12");
assert.sameValue(new Intl.NumberFormat("ja", {notation: "compact"}).format(1e16), "1京");

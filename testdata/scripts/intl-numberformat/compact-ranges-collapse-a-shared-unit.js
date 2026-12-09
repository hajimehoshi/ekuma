// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "formatRange with compact notation writes a compact unit that both ends share once, and keeps both when their plural forms differ"
---*/

const russianShort = new Intl.NumberFormat("ru-RU", {notation: "compact", compactDisplay: "short"});
const russianLong = new Intl.NumberFormat("ru-RU", {notation: "compact", compactDisplay: "long"});
const frenchLong = new Intl.NumberFormat("fr-FR", {notation: "compact", compactDisplay: "long"});
assert.sameValue(russianShort.formatRange(44344.84, "1e5"), "44\u2013100\u00a0тыс.");
assert.sameValue(russianLong.formatRange(1000, "1e5"), "1 тысяча \u2013 100 тысяч");
assert.sameValue(russianLong.formatRange(5000, "1e5"), "5\u2013100 тысяч");
assert.sameValue(frenchLong.formatRange(1e6, 2e6), "1 million \u2013 2 millions");

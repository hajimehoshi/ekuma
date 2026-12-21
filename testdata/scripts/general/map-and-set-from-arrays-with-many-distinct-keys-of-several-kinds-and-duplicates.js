// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Map and Set from arrays with many distinct keys of several kinds and duplicates"
flags: [noStrict]
---*/

var o = {}, src = [];
for (var i = 0; i < 16; i++) src.push(i);
for (var i = 0; i < 40; i++) src.push("k" + i % 20, i % 8, o, 10n ** 30n);
var s = new Set(src), m = new Map(src.map((k, i) => [k, i]));
assert.sameValue(s.size, 38);
assert.sameValue(m.size, 38);
assert.sameValue(s.has("k19"), true);
assert.sameValue(s.has(7), true);
assert.sameValue(s.has(o), true);
assert.sameValue(s.has(10n ** 30n), true);
assert.sameValue(m.get("k0"), 96);
assert.sameValue(m.get(o), 174);
assert.compareArray([...s].slice(14, 19), [14, 15, "k0", o, 10n ** 30n]);

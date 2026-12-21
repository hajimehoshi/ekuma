// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "array with a few holes"
flags: [noStrict]
---*/

var a = []; a[40] = 40; for (var i = 0; i < 40; i++) if (i % 10 !== 5) a[i] = i;
var n = 0; a.forEach(function () { n++; });
assert.sameValue(a.length, 41);
assert.sameValue(5 in a, false);
assert.sameValue(6 in a, true);
assert.sameValue(a[40], 40);
assert.sameValue(n, 37);
assert.compareArray(Object.keys(a).slice(4, 7), ["4", "6", "7"]);
assert.sameValue(a.indexOf(undefined), -1);
assert.sameValue(a.includes(undefined), true);
assert.sameValue(a.findIndex(function (v) { return v === undefined; }), 5);

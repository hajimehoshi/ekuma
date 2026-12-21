// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "parse after a syntax error"
flags: [noStrict]
---*/

try { JSON.parse('[1,{"a":[2,'); } catch (e) {}
const result = JSON.parse('[3,{"b":4}]');
assert.sameValue(result.length, 2);
assert.sameValue(result[0], 3);
assert.compareArray(Object.keys(result[1]), ["b"]);
assert.sameValue(result[1].b, 4);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "JSON.stringify of objects whose keys and nested values are longer than 1 MiB, or a few hundred characters with a gap"
---*/

const key = "k".repeat(300);
const value = "v".repeat(300);
assert.sameValue(JSON.stringify({ u: undefined, a: 1, [key]: { x: value }, b: true }, undefined, "  "),
	'{\n  "a": 1,\n  "' + key + '": {\n    "x": "' + value + '"\n  },\n  "b": true\n}');

const big = "a".repeat((1 << 20) + 1024);
const mediumKey = "k".repeat(512);
assert.sameValue(JSON.stringify({ k: { v: big } }), '{"k":{"v":"' + big + '"}}');
assert.sameValue(JSON.stringify({ [big]: {} }), '{"' + big + '":{}}');
assert.sameValue(JSON.stringify({ [mediumKey]: { v: big } }), '{"' + mediumKey + '":{"v":"' + big + '"}}');

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Map and Set distinguish multiword BigInt keys by value and sign"
---*/

const map = new Map();
const set = new Set();
for (let i = 0; i < 20; i++) {
	map.set(i, i);
	set.add(i);
}
const key = (1n << 256n) + 123n;
const lookup = (1n << 256n) + 123n;
map.set(key, "pos");
map.set(-key, "neg");
set.add(key);
set.add(-key);
assert.sameValue(map.get(lookup), "pos");
assert.sameValue(map.get(-lookup), "neg");
assert.sameValue(set.has(lookup), true);
assert.sameValue(set.has(-lookup), true);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "appending to an array whose prototype inherits from a proxy"
flags: [noStrict]
---*/

var calls = 0;
var arr = [1, 2];
arr[2] = 3;
Object.setPrototypeOf(Array.prototype, new Proxy({}, { set(t, k, v, r) { calls++; assert.sameValue(k, "3"); return true; } }));
arr[3] = 4;
Object.setPrototypeOf(Array.prototype, Object.prototype);
assert.sameValue(calls, 1);
assert.sameValue(arr.length, 3);

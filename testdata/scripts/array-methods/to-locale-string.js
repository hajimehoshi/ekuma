// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array and typed array locale formatting observes holes, inherited elements and formatting options"
---*/

assert.sameValue([1234.5, 1n].toLocaleString("de"), "1.234,5,1");
assert.sameValue(new Float64Array([0.5]).toLocaleString("en", {style: "percent"}), "50%");
assert.sameValue([1, , , 4].toLocaleString("en-US"), "1,,,4");
const proto = Object.assign(Object.create(Array.prototype), {1: 2});
assert.sameValue(Object.setPrototypeOf([1, , 3], proto).toLocaleString("en-US"), "1,2,3");
assert.sameValue(new Int16Array([-10, 0, 10]).toLocaleString("en-US"), "-10,0,10");

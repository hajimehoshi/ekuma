// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "JSON.stringify of long arrays of numbers writes -0 as 0 and non-finite numbers and holes as null, also with a replacer or a gap"
---*/

const ints = [];
for (let i = -50; i < 150; i++) ints.push(i);
const sInts = JSON.stringify(ints);
assert.sameValue(sInts, "[" + ints.join(",") + "]");

const nums = [];
for (let i = 0; i < 100; i++) nums.push(i + 0.5);
nums.push(-0, NaN, Infinity, -Infinity);
const sNums = JSON.stringify(nums);
assert.sameValue(sNums.endsWith(",0,null,null,null]"), true);

const sSpace = JSON.stringify(ints.slice(0, 3), null, 2);
assert.sameValue(sSpace, "[\n  -50,\n  -49,\n  -48\n]");
const sRepl = JSON.stringify(ints, (k, v) => k === "0" ? 9999 : v);
assert.sameValue(sRepl.startsWith("[9999,-49,"), true);

const extended = ints.slice();
extended.length += 2;
const sExt = JSON.stringify(extended);
assert.sameValue(sExt.endsWith(",149,null,null]"), true);

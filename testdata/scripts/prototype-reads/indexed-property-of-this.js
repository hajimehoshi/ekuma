// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "A method reads indexed elements through this across integer arrays, fractional arrays and objects"
---*/

class Box {
	constructor(a) { this.a = a; }
	at(i) { return this.a[i]; }
}
const ints = [];
for (let i = 0; i < 200; i++) ints.push(i * 2);
const nums = [];
for (let i = 0; i < 40; i++) nums.push(i + 0.5);
const b1 = new Box(ints);
const b2 = new Box(nums);
let sum = 0;
for (let i = 0; i < 50; i++) {
	sum += b1.at(i) + b2.at(i % 40);
}
const b3 = new Box({0: 7});
assert.sameValue(sum + b3.at(0), 3307);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "(y & mask) << shift added to a sum keeps the variables that the parts are assigned to"
---*/

const results = (() => {
	function right(y, s) { s += (y & 7) << 1; return s; }
	function left(y) { y = ((y & 7) << 1) + y; return y; }
	function keepShift(y, s) { y &= 7; y <<= 1; s += y; return [s, y]; }
	function keepBoth(y, s, z) { y &= 7; z = y << 1; s += z; return [s, y, z]; }
	function addMask(y) { y &= 7; y += y << 1; return y; }
	function double(y, s) { s = (y & 7) << 1; s += s; return s; }
	function keepMask(y, s) { y &= 7; s += y << 1; return [s, y]; }
	function shiftIntoSum(y, s) { y &= 7; s = (y << 1) + s; return [s, y]; }
	const out = [];
	for (const y of [13, { valueOf() { return 5; } }]) {
		out.push(left(y), addMask(y), double(y, 10));
		for (const s of [10, "sum"]) {
			out.push(right(y, s), keepShift(y, s), keepBoth(y, s, 0), keepMask(y, s), shiftIntoSum(y, s));
		}
	}
	return out;
})();

assert.compareArray(results.flat(Infinity), [
	23, 15, 20, 20,
	20, 10,
	20, 5, 10,
	20, 5,
	20, 5,
	"sum10",
	"sum10", 10,
	"sum10", 5, 10,
	"sum10", 5,
	"10sum", 5,
	15, 15, 20, 20,
	20, 10,
	20, 5, 10,
	20, 5,
	20, 5,
	"sum10",
	"sum10", 10,
	"sum10", 5, 10,
	"sum10", 5,
	"10sum", 5,
]);

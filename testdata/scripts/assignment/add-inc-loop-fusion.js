// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "addition followed by loop counter increment and backward branch matches unfused execution across numeric, aliasing, and type-change cases"
---*/

function floatLoopConst() {
	var sum = 0;
	var a = 0.1;
	var incr = 1.1;
	for (var i = 0; i < 100; i++) {
		sum += a * a;
		a += incr;
	}
	return [sum, a, i];
}
var r1 = floatLoopConst();
assert.sameValue(r1[2], 100);
assert.sameValue(Math.abs(r1[1] - 110.1) < 1e-9, true);

function addLoopVarLimit(limit) {
	var s = 0;
	var step = 2;
	for (var i = 0; i < limit; i++) {
		s += step;
	}
	return [s, i];
}
assert.compareArray(addLoopVarLimit(10), [20, 10]);
assert.compareArray(addLoopVarLimit(0), [0, 0]);
assert.compareArray(addLoopVarLimit(NaN), [0, 0]);
assert.compareArray(addLoopVarLimit("5"), [10, 5]);

function aliasCounterLoop() {
	var total = 0;
	for (var i = 0; i < 10; i++) {
		total += i;
		i = i + 1;
	}
	return [total, i];
}
assert.compareArray(aliasCounterLoop(), [20, 10]);

function nonNumericAddThenInc() {
	var s = "";
	for (var i = 0; i < 5; i++) {
		s += "a";
	}
	return [s, i];
}
assert.compareArray(nonNumericAddThenInc(), ["aaaaa", 5]);

function counterBecomesString() {
	var s = 0;
	for (var i = 0; i < 6; i++) {
		if (i === 3) {
			i = "3";
		}
		s += 1;
	}
	return [s, i];
}
assert.compareArray(counterBecomesString(), [6, 6]);

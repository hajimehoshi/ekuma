// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Nested and recursive calls mixing fused CallUndef+Add with non-fused returns, block boundaries, and exception unwinds"
---*/

function leafNum(n) {
	if (n <= 0) return 1;
	return n * 2;
}

function maybeThrow(n, fail) {
	if (fail) throw new Error("boom");
	return n + 3;
}

// Recursive depth > 64 crosses frameBlockSize (64) boundaries on both push and pop.
function recurseMixed(n) {
	if (n <= 0) return 1;
	let acc = 0;
	// Fused CallUndef + Add.
	acc += recurseMixed(n - 1);
	// Non-fused numeric return followed by subtraction at the same frame depth.
	const v = leafNum(n);
	const diff = acc - v;
	return diff + v + 1;
}

function callNonFused(n) {
	// Next instruction after CallUndef is subtraction, not addition.
	const x = leafNum(n);
	return x - 1;
}

function FusedCtor(x) {
	this.x = x;
	return 42;
}

// Warm fused CallUndef + Add, then reuse the same frame slot via non-fused call,
// exception unwind, apply, and constructor call.
let total = 0;
for (let i = 0; i < 10; i++) {
	total += maybeThrow(i, false);
	const nf = callNonFused(i + 1);
	assert.sameValue(nf, (i + 1) * 2 - 1, "non-fused call after fused call");
}
assert.sameValue(total, 75, "sum of fused calls");

// Throw inside a fused CallUndef + Add, catch, then immediately reuse the frame slot
// for a non-fused numeric return.
let caught = 0;
for (let i = 0; i < 5; i++) {
	let s = 10;
	try {
		s += maybeThrow(i, true);
	} catch (e) {
		caught++;
	}
	assert.sameValue(s, 10, "accumulator unchanged on throw");
	assert.sameValue(callNonFused(5), 9, "non-fused return after unwind");
}
assert.sameValue(caught, 5, "all throws caught");

// Reuse frame slot via apply and constructor after fused call.
let s2 = 0;
s2 += maybeThrow(4, false);
const applied = leafNum.apply(null, [6]);
assert.sameValue(applied - 2, 10, "apply return not fused");
const inst = new FusedCtor(9);
assert.sameValue(inst.x, 9, "constructor return after fused call");
assert.sameValue(s2, 7, "fused call before apply/new");

// Deep recursion crossing frame block boundary (depth 70 > 64).
assert.sameValue(recurseMixed(70), 71, "deep mixed fused/non-fused recursion");

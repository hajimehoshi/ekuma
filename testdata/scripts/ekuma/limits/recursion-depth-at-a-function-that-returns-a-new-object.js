// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "the recursion limit is the same for a function that only returns a new object and for one that does more"
flags: [noStrict]
---*/

function Pair(a, b) {
	this.a = a;
	this.b = b;
}
function cons(a, b) {
	return new Pair(a, b);
}
var count = 0;
function plainCons(a, b) {
	count++;
	return new Pair(a, b);
}
for (var i = 0; i < 20; i++) {
	cons(i, i + 1);
	plainCons(i, i + 1);
}
function maxDepth(fn) {
	function rec(d) {
		if (d > 0) {
			return rec(d - 1);
		}
		return fn(1, 2);
	}
	var lo = 1, hi = 1;
	for (;;) {
		try {
			rec(hi);
			lo = hi;
			hi *= 2;
		} catch (e) {
			if (!(e instanceof RangeError)) {
				throw e;
			}
			break;
		}
	}
	while (lo + 1 < hi) {
		var mid = (lo + hi) >> 1;
		try {
			rec(mid);
			lo = mid;
		} catch (e) {
			if (!(e instanceof RangeError)) {
				throw e;
			}
			hi = mid;
		}
	}
	return lo;
}
var warmDepth = maxDepth(cons);
var plainDepth = maxDepth(plainCons);
assert.sameValue(warmDepth, plainDepth);

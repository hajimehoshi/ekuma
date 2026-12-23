// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "method calls including pop, push, Math.min/max, and JS methods fuse with following addition"
---*/

function sumPop(arr) {
	var s = 0;
	var n = arr.length;
	for (var i = 0; i < n; i++) {
		s += arr.pop();
	}
	return s;
}

assert.sameValue(sumPop([1, 2, 3, 4, 5]), 15);
assert.sameValue(sumPop([0.5, 1.5, 2.5]), 4.5);
assert.sameValue(sumPop([1, "2", 3]), "321");
assert.sameValue(Number.isNaN((function() {
	var a = [];
	var s = 0;
	s += a.pop();
	return s;
})()), true);

function sumPush(n) {
	var a = [];
	var s = 0;
	for (var i = 0; i < n; i++) {
		s += a.push(i);
	}
	return s;
}
assert.sameValue(sumPush(10), 55);

function sumMinMax(n) {
	var s = 0;
	for (var i = 0; i < n; i++) {
		s += Math.min(i, 5);
		s += Math.max(i, 5);
	}
	return s;
}
assert.sameValue(sumMinMax(10), 95);

var obj = {
	v: 7,
	leaf() { return this.v; },
	compute(x) {
		var t = x * 2;
		return t + this.v;
	},
	str(x) { return "a" + x; },
};

function sumMethods(o, n) {
	var s = 0;
	for (var i = 0; i < n; i++) {
		s += o.leaf();
		s += o.compute(i);
	}
	return s;
}
assert.sameValue(sumMethods(obj, 5), 90);

function sumMethodNonNumeric(o) {
	var s = 1;
	s += o.str(2);
	return s;
}
assert.sameValue(sumMethodNonNumeric(obj), "1a2");

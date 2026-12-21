// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a member target keeps its object while a getter, an iterator step or an initializer reassigns the variable"
---*/

// it reassigns a when its first value is read.
function iterable(f) {
	return {[Symbol.iterator]() { return {next() { f(); return {value: 1, done: false}; }, return() { return {}; }}; }};
}

(function() {
	var a = {}, old = a;
	Object.defineProperty(a, "k", {get() { a = {}; return 1; }, set(v) { this.v = v; }});
	a.k++;
	assert.sameValue(old.v, 2);
	assert.sameValue(a.v, undefined);
})();

(function() {
	var a = {}, old = a;
	[a.k] = iterable(() => { a = {}; });
	assert.sameValue(old.k, 1);
	assert.sameValue(a.k, undefined);
})();

(function() {
	var a = {}, old = a, j = "k";
	[a[j] = (a = {}, 1)] = [];
	assert.sameValue(old.k, 1);
	assert.sameValue(a.k, undefined);
})();

(function() {
	var a = {}, old = a, j = "k";
	({p: a[j]} = {get p() { a = {}; return 1; }});
	assert.sameValue(old.k, 1);
	assert.sameValue(a.k, undefined);
})();

(function() {
	var a = {}, old = a;
	for ([a.k] of [iterable(() => { a = {}; })]);
	assert.sameValue(old.k, 1);
	assert.sameValue(a.k, undefined);
})();

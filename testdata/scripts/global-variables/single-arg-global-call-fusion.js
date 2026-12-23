// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "single-argument global calls fuse with addition and handle redefinition, getters, non-callables, and deletions"
flags: [noRepeat]
noRepeatReason: "mutates and deletes properties on globalThis across warm call sites"
---*/

globalThis.__gLeaf = function(x) { return x; };
globalThis.__gRec = function(n) { return n <= 1 ? n : __gRec(n - 1) + 1; };
globalThis.__gStr = function(x) { return "v" + x; };
globalThis.__gThis = function(x) { return this; };

function sumLeaf(n) {
	var s = 0;
	for (var i = 0; i < n; i++) {
		s += __gLeaf(i);
	}
	return s;
}
assert.sameValue(sumLeaf(20), 190);

function sumLiteral() {
	var s = 0;
	for (var i = 0; i < 10; i++) {
		s += __gLeaf(3);
	}
	return s;
}
assert.sameValue(sumLiteral(), 30);

function sumRec(n) {
	var s = 0;
	for (var i = 0; i < n; i++) {
		s += __gRec(i);
	}
	return s;
}
assert.sameValue(sumRec(8), 28);

function callNonNumber(x) {
	var s = 1;
	s += __gStr(x);
	return s;
}
assert.sameValue(callNonNumber(5), "1v5");

function callWithThis(x) {
	return __gThis(x);
}
if ((function() { return this; })() === undefined) {
	assert.sameValue(callWithThis(1), undefined);
} else {
	assert.sameValue(callWithThis(1), globalThis);
}

// Getter on globalThis runs before reading the local argument.
function getterMutatesArg() {
	var local = 10;
	Object.defineProperty(globalThis, "__gGetter", {
		get() {
			local = 42;
			return function(v) { return v; };
		},
		configurable: true,
	});
	return __gGetter(local);
}
assert.sameValue(getterMutatesArg(), 42);
delete globalThis.__gGetter;

// Warm site observes global replaced with non-callable, then deleted.
globalThis.__gSwap = function(x) { return x + 1; };
function callSwap(x) {
	return __gSwap(x);
}
assert.sameValue(callSwap(4), 5);
globalThis.__gSwap = 123;
assert.throws(TypeError, function() { callSwap(4); });
delete globalThis.__gSwap;
assert.throws(ReferenceError, function() { callSwap(4); });

delete globalThis.__gLeaf;
delete globalThis.__gRec;
delete globalThis.__gStr;
delete globalThis.__gThis;

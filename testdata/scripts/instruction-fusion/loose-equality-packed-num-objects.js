// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Loose equality between packed numeric-slot objects and interned strings invokes ToPrimitive"
---*/

// Object literals with 1..4 numeric properties use packed numeric slots (objectWithNums).
const lit1 = { a: 1 };
const lit2 = { a: 1, b: 2 };
const lit3 = { a: 1, b: 2, c: 3 };
const lit4 = { a: 1, b: 2, c: 3, d: 4 };

for (const obj of [lit1, lit2, lit3, lit4]) {
	assert.sameValue(obj == "[object Object]", true);
	assert.sameValue("[object Object]" == obj, true);
	assert.sameValue(obj != "[object Object]", false);
	assert.sameValue("[object Object]" != obj, false);

	let eqBranch = false;
	if (obj == "[object Object]") eqBranch = true;
	assert.sameValue(eqBranch, true);

	let neBranch = false;
	if (obj != "[object Object]") neBranch = true;
	assert.sameValue(neBranch, false);

	let revEqBranch = false;
	if ("[object Object]" == obj) revEqBranch = true;
	assert.sameValue(revEqBranch, true);

	let revNeBranch = false;
	if ("[object Object]" != obj) revNeBranch = true;
	assert.sameValue(revNeBranch, false);
}

// Simple constructors (NewSimpleInstance*) allocating 1..4 packed numeric fields.
function C1(a) { this.a = a; }
function C2(a, b) { this.a = a; this.b = b; }
function C3(a, b, c) { this.a = a; this.b = b; this.c = c; }
function C4(a, b, c, d) { this.a = a; this.b = b; this.c = c; this.d = d; }

for (let i = 0; i < 4; i++) {
	const instances = [new C1(1), new C2(1, 2), new C3(1, 2, 3), new C4(1, 2, 3, 4)];
	for (const inst of instances) {
		assert.sameValue(inst == "[object Object]", true);
		assert.sameValue(inst != "[object Object]", false);
		let taken = false;
		if (inst == "[object Object]") taken = true;
		assert.sameValue(taken, true);
	}
}

// Spread clones of packed numeric-slot objects.
for (const src of [lit1, lit2, lit3, lit4]) {
	const clone = { ...src };
	assert.sameValue(clone == "[object Object]", true);
	assert.sameValue("[object Object]" == clone, true);
	assert.sameValue(clone != "[object Object]", false);
	let taken = false;
	if (clone != "[object Object]") taken = true;
	assert.sameValue(taken, false);
}

// Custom Symbol.toPrimitive, valueOf, and toString on prototype while instance keeps packed numeric slots.
function WithToPrim(a, b) { this.a = a; this.b = b; }
WithToPrim.prototype[Symbol.toPrimitive] = function() { return "prim-val"; };
for (let i = 0; i < 4; i++) {
	const o = new WithToPrim(1, 2);
	assert.sameValue(o == "prim-val", true);
	assert.sameValue("prim-val" == o, true);
	assert.sameValue(o != "prim-val", false);
	let hit = false;
	if (o == "prim-val") hit = true;
	assert.sameValue(hit, true);
}

function WithValueOf(a, b) { this.a = a; this.b = b; }
WithValueOf.prototype.valueOf = function() { return "vo-val"; };
for (let i = 0; i < 4; i++) {
	const o = new WithValueOf(3, 4);
	assert.sameValue(o == "vo-val", true);
	assert.sameValue("vo-val" == o, true);
	assert.sameValue(o != "vo-val", false);
	let hit = false;
	if (o == "vo-val") hit = true;
	assert.sameValue(hit, true);
}

function WithToString(a, b) { this.a = a; this.b = b; }
WithToString.prototype.toString = function() { return "ts-val"; };
for (let i = 0; i < 4; i++) {
	const o = new WithToString(5, 6);
	assert.sameValue(o == "ts-val", true);
	assert.sameValue("ts-val" == o, true);
	assert.sameValue(o != "ts-val", false);
	let hit = false;
	if (o == "ts-val") hit = true;
	assert.sameValue(hit, true);
}

// Non-callable valueOf and toString on a packed numeric-slot object must throw TypeError.
assert.throws(TypeError, function() {
	return ({ valueOf: 1, toString: 2 }) == "x";
});
assert.throws(TypeError, function() {
	return "x" == ({ valueOf: 1, toString: 2 });
});
assert.throws(TypeError, function() {
	return ({ valueOf: 1, toString: 2 }) != "x";
});
assert.throws(TypeError, function() {
	if (({ valueOf: 1, toString: 2 }) == "x") return 1;
	return 0;
});
assert.throws(TypeError, function() {
	if (({ valueOf: 1, toString: 2 }) != "x") return 1;
	return 0;
});

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Computed getter and setter stack traces do not contain a trailing double space while Function.prototype.name keeps the get/set prefix"
---*/

const key = "foo";
const empty = "";
let capturedStack;

const obj = {
	get [key]() {
		return new Error("obj-get").stack;
	},
	set [key](v) {
		capturedStack = new Error("obj-set").stack;
	},
	get [empty]() {
		return new Error("obj-empty-get").stack;
	},
	set [empty](v) {
		capturedStack = new Error("obj-empty-set").stack;
	},
};

class C {
	get [key]() {
		return new Error("cls-get").stack;
	}
	set [key](v) {
		capturedStack = new Error("cls-set").stack;
	}
}

function id(value) {
	return value;
}

@id
class D {
	get [key]() {
		return new Error("dec-get").stack;
	}
	set [key](v) {
		capturedStack = new Error("dec-set").stack;
	}
}

function checkNoDoubleSpace(stack, label) {
	const frame = stack.split("\n")[1];
	assert.sameValue(frame.includes("get  "), false, label + ": " + frame);
	assert.sameValue(frame.includes("set  "), false, label + ": " + frame);
}

checkNoDoubleSpace(obj[key], "obj getter");
obj[key] = 1;
checkNoDoubleSpace(capturedStack, "obj setter");

checkNoDoubleSpace(obj[empty], "obj empty getter");
obj[empty] = 1;
checkNoDoubleSpace(capturedStack, "obj empty setter");

const c = new C();
checkNoDoubleSpace(c[key], "class getter");
c[key] = 1;
checkNoDoubleSpace(capturedStack, "class setter");

const d = new D();
checkNoDoubleSpace(d[key], "decorated class getter");
d[key] = 1;
checkNoDoubleSpace(capturedStack, "decorated class setter");

// JS-observable Function.prototype.name must remain unchanged.
assert.sameValue(Object.getOwnPropertyDescriptor(obj, key).get.name, "get foo");
assert.sameValue(Object.getOwnPropertyDescriptor(obj, key).set.name, "set foo");
assert.sameValue(Object.getOwnPropertyDescriptor(obj, empty).get.name, "get ");
assert.sameValue(Object.getOwnPropertyDescriptor(obj, empty).set.name, "set ");
assert.sameValue(Object.getOwnPropertyDescriptor(C.prototype, key).get.name, "get foo");
assert.sameValue(Object.getOwnPropertyDescriptor(C.prototype, key).set.name, "set foo");
assert.sameValue(Object.getOwnPropertyDescriptor(D.prototype, key).get.name, "get foo");
assert.sameValue(Object.getOwnPropertyDescriptor(D.prototype, key).set.name, "set foo");

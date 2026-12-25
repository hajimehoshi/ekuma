// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "the stack trace of an error in new C(a, b) shows the function that returns the new object, for a constructor that throws and for a value that is not a constructor"
---*/

let Pair = function(car, cdr) {
	this.car = car;
	this.cdr = cdr;
};
function cons(car, cdr) {
	return new Pair(car, cdr);
}
for (let i = 0; i < 20; i++) cons(i, i + 1);

Pair = function ThrowingCtor(a, b) {
	assert.sameValue(new.target, ThrowingCtor);
	throw new EvalError("thrown by the constructor");
};
let error;
try {
	cons(1, 2);
} catch (e) {
	error = e;
}
assert.sameValue(error instanceof EvalError, true);
assert.sameValue(error.stack.includes("cons"), true, error.stack);
assert.sameValue(error.stack.includes("ThrowingCtor"), true, error.stack);

Pair = 123;
try {
	cons(1, 2);
} catch (e) {
	error = e;
}
assert.sameValue(error instanceof TypeError, true);
assert.sameValue(error.stack.includes("cons"), true, error.stack);

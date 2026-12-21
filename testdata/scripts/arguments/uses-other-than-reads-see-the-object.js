// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Uses of arguments other than reads of its length and elements, next to such reads, see the arguments object"
---*/

function isArguments(v) {
	return Object.prototype.toString.call(v) === "[object Arguments]";
}
function self() {
	return this;
}

function method() {
	assert.sameValue(arguments.length, 1);
	assert.sameValue(isArguments(arguments[0]()), true);
}
method(self);

function tag() {
	assert.sameValue(arguments.length, 1);
	assert.sameValue(isArguments(arguments[0]``), true);
}
tag(self);

function assign() {
	arguments[0] += 2;
	return arguments[0];
}
assert.sameValue(assign(1), 3);

function update() {
	arguments[0]++;
	return arguments[0];
}
assert.sameValue(update(1), 2);

function destructure() {
	[arguments[0]] = [2];
	return arguments[0];
}
assert.sameValue(destructure(1), 2);

function forIn() {
	for (arguments[0] in { k: 1 });
	return arguments[0];
}
assert.sameValue(forIn(1), "k");

function forOf() {
	for (arguments[0] of [2]);
	return arguments[0];
}
assert.sameValue(forOf(1), 2);

function remove() {
	assert.sameValue(delete arguments[0], true);
	assert.sameValue(arguments[0], undefined);
}
remove(1);

function optional() {
	assert.sameValue(arguments[0], 1);
	assert.sameValue(arguments?.[1], 2);
}
optional(1, 2);

function arrow() {
	assert.sameValue(arguments[0], 1);
	assert.sameValue((() => arguments[1])(), 2);
}
arrow(1, 2);

function* generator() {
	yield [arguments.length, arguments[1]];
}
assert.compareArray(generator(1, 2).next().value, [2, 2]);

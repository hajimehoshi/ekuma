// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a stack trace shows the names as they were when the error was created"
flags: [noStrict, noRepeat]
noRepeatReason: "it starts with the original Error.prototype.name"
---*/

function Thing() {}
Thing.prototype.make = function make() {
	return new Error("m");
};
var thing = new Thing();
function head(e) {
	return e.stack.split("\n").slice(0, 2);
}

var early = thing.make();
var reference = head(thing.make());
Object.defineProperty(Thing, "name", {value: "Renamed"});
Error.prototype.name = "Renamed";
assert.compareArray(head(early), reference);
assert.sameValue(head(thing.make()).every((line, i) => line === reference[i]), false);

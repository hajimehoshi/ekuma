// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "an elision in array destructuring does not read the value of the iterator result"
flags: [noStrict]
---*/

function iter(log) {
	return {[Symbol.iterator]() { return {
		next() { log.push("n"); return {get done() { log.push("done"); return false; }, get value() { log.push("val"); return 1; }}; },
		return() { log.push("ret"); return {}; },
	}; }};
}
var log = [], a;
var [,] = iter(log);
assert.compareArray(log, ["n", "done", "ret"]);
log = [];
[a, , ] = iter(log);
assert.compareArray(log, ["n", "done", "val", "n", "done", "ret"]);
log = [];
(function([, x]) {})(iter(log));
assert.compareArray(log, ["n", "done", "n", "done", "val", "ret"]);
log = [];
for (var [,] of [iter(log)]);
assert.compareArray(log, ["n", "done", "ret"]);
log = [];
try { var [,] = {[Symbol.iterator]() { return {next() { throw 1; }, return() { log.push("ret"); }}; }}; } catch (e) { log.push("caught"); }
var [, , b] = [1, 2, 3];
assert.compareArray(log, ["caught"]);
assert.sameValue(b, 3);

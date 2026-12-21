// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "template literals"
flags: [noStrict]
---*/

var log = [];
var a = {toString() { log.push("a"); return "A"; }};
var b = {toString() { log.push("b"); return "B"; }, valueOf() { return "ignored"; }};
function f(x) { log.push("f" + x); return x; }
var t = `<${a}|${f(1)}|${b}${''}${f(2)}>`;
var out = "";
for (var i = 0; i < 50; i++) out = `${out}${i % 10}`;
assert.sameValue(t, "<A|1|B2>");
assert.compareArray(log, ["a", "f1", "b", "f2"]);
assert.sameValue(out.length, 50);
assert.sameValue(out.slice(-5), "56789");
assert.sameValue(`${''}`.length, 0);
assert.sameValue(`x`, "x");

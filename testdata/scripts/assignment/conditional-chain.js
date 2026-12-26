// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Right-nested conditional chains parse, compile, and evaluate iteratively"
---*/

// Long right-nested conditional chain (exceeds wasm MaxParserDepth = 400).
const chainLen = 1000;
let parts = [];
for (let i = 0; i < chainLen; i++) {
	parts.push(`x === ${i} ? ${i * 2}`);
}
parts.push(String(-1));
const evalChain = new Function("x", "return " + parts.join(" : ") + ";");
assert.sameValue(evalChain(0), 0);
assert.sameValue(evalChain(499), 998);
assert.sameValue(evalChain(chainLen - 1), (chainLen - 1) * 2);
assert.sameValue(evalChain(chainLen), -1);

// Local variable self-consequent chain (x ? x : y ? y : z) in fresh register context.
function firstTruthy(a, b, c, d) {
	return (a ? a : b ? b : c ? c : d) + 1;
}
assert.sameValue(firstTruthy(0, "", null, 41), 42);
assert.sameValue(firstTruthy(0, 9, 10, 11), 10);

// Assignment, arrow function, and yield in the final alternate of a conditional chain.
let assigned = 0;
assert.sameValue(false ? 1 : false ? 2 : assigned = 7, 7);
assert.sameValue(assigned, 7);

const arrowAlt = false ? () => 1 : false ? () => 2 : x => x + 1;
assert.sameValue(arrowAlt(41), 42);

function* genAlt() {
	return false ? 1 : false ? 2 : yield 3;
}
const g = genAlt();
assert.sameValue(g.next().value, 3);
assert.sameValue(g.next(99).value, 99);

// Cover grammar errors in chained conditional tests and alternates are rejected.
assert.throws(SyntaxError, () => new Function("return false ? 1 : {a = 1} ? 2 : 3;"));
assert.throws(SyntaxError, () => new Function("return false ? 1 : false ? 2 : {a = 1};"));

// `in` is allowed in consequents (+In) and disallowed in alternates (~In) in a for-init header.
let initVal = 0;
for (let x = false ? "a" in {} : true ? "p" in {p: 1} : 0; false; ) {
	initVal = x;
}
assert.sameValue(initVal, 0);
assert.throws(SyntaxError, () => new Function("for (let x = false ? 1 : false ? 2 : 'a' in {}; false; ) {}"));

// String-valued conditional chain (exercises stringValued iterative check in string appends).
let strParts = [];
for (let i = 0; i < 600; i++) {
	strParts.push(`x === ${i} ? "s${i}"`);
}
strParts.push('"end"');
const evalStr = new Function("x", 'let out = ""; out += ' + strParts.join(" : ") + "; return out;");
assert.sameValue(evalStr(599), "s599");
assert.sameValue(evalStr(600), "end");

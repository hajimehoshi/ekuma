// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "prepended strings read in every way"
flags: [noStrict]
---*/

function pre(s) {
	var cs = Array.from(s), r = "";
	for (var i = cs.length; i-- > 0;) r = cs[i] + r;
	return r;
}
var d = "9876543210".repeat(4);
var o = {};
o[d] = 1;
var o2 = {};
o2[pre(d)] = 2;
assert.sameValue(pre(d).length, 40);
assert.sameValue(o[pre(d)], 1);
assert.sameValue(o2[d], 2);
assert.sameValue(pre(d) in o, true);
assert.sameValue(o.hasOwnProperty(pre(d)), true);
assert.sameValue(new Map([[d, "m"]]).get(pre(d)), "m");
assert.sameValue(new Set([pre(d)]).has(d), true);
assert.sameValue(pre(d) === d, true);
assert.sameValue(d === pre(d), true);
assert.sameValue(pre(d) == d, true);
assert.sameValue("9876" < pre(d), true);
assert.sameValue(pre(d) < "9877", true);
assert.sameValue([pre(d), "99", "9"].sort()[1] === d, true);
assert.sameValue(pre(d)[1], "8");
assert.sameValue(pre(d).charCodeAt(39), 48);
assert.sameValue(pre(d).at(-2), "1");
assert.sameValue(pre(d).slice(10, 13), "987");
assert.sameValue(pre(d).substring(37), "210");
assert.sameValue(pre(d).indexOf("10", 5), 8);
assert.sameValue(pre(d).lastIndexOf("98"), 30);
assert.sameValue(pre(d).startsWith("987"), true);
assert.sameValue(pre(d).split("0").length, 5);
assert.sameValue(/(\d)0(\d)/.exec(pre(d)).index, 8);
assert.sameValue(pre(d).replace(/0/g, "").length, 36);
assert.sameValue(pre(d).match(/9/g).length, 4);
assert.sameValue(JSON.stringify(pre(d)) === '"' + d + '"', true);
assert.sameValue(JSON.parse(pre('{"a":[1,2,3],"b":"xyzxyzxyzxyzxyz"}')).b, "xyzxyzxyzxyzxyz");
assert.sameValue(+pre("1234567890123456789012345678901234"), 1.2345678901234568e+33);
assert.sameValue(BigInt(pre(d)) === BigInt(d), true);
assert.sameValue(pre(d) == BigInt(d), true);
assert.sameValue(BigInt(d) - 1n < pre(d), true);
assert.sameValue(eval(pre("1+2+3+4+5+6+7+8+9+10+11+12+13+14")), 105);
assert.sameValue((0, eval)(pre("'abcdefghij' + 'klmnopqrstuvwxyz'.length")), "abcdefghij16");

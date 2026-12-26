// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Atomic-loop drain omission and parked unanchored search preserve match semantics and run in linear time"
---*/

function check(re, str, expected, index) {
	const r = re.exec(str);
	if (expected === null) {
		assert.sameValue(r, null);
		return;
	}
	assert.sameValue(r !== null, true);
	assert.compareArray(Array.from(r), expected);
	if (index !== undefined) {
		assert.sameValue(r.index, index);
	}
}

// Disjoint, at-end, boundary (min 0 entry retry vs min >= 1), and total continuations.
check(/\s+$/, "  x   ", ["   "], 3);
check(/\s*$/, "  x", [""], 3);
check(/[abc]*d/, "abxd", ["d"], 3);
check(/[^0-9]+0/, "ab0", ["ab0"], 0);
check(/[^α]+α/u, "abαc", ["abα"], 0);
check(/[ab]*\ba/, "abx", ["a"], 0);
check(/[ab]*\bb/, "x ab", null);
check(/\w+\b=/, "ab cd=", ["cd="], 3);
check(/\w*\b=/, "ab=c", ["ab="], 0);
check(/\w+(a|)/, "test", ["test", ""], 0);
check(/(\d*)(\D*)/, "12ab", ["12ab", "12", "ab"], 0);

// Start-anchored siblings allow parking; unanchored and multiline ^ siblings must not.
check(/^y|\s*$/, "  x  ", ["  "], 3);
check(/^x|^y|\s*$/, "  z  ", ["  "], 3);
check(/(^x)|[ab]*c/, "abx abc", ["abc", undefined], 4);
check(/x|\s*$/, "  x", ["x"], 2);
check(/b*$|/, "bx", [""], 0);
check(/^b|[a\n]*$/m, "a\nb", ["a"], 0);
check(/[a\n]*$/m, "a\nax", ["a"], 0);

// Backreferences to captures opened before the loop must not park; captures after the loop may.
check(/(A+)9\1/, "AA9A", ["A9A", "A"], 1);
check(/(?<g0>A+9)\k<g0>/, "AA9A9", ["A9A9", "A9"], 1);
check(/A+(9)\1/, "AAA!AA99", ["AA99", "9"], 4);

// Bounded repeats, \B, and multi-code-unit bodies must not skip valid matches.
check(/a{1,2}b/, "aaab", ["aab"], 1);
check(/[ab]+\Bb/, "ab", ["ab"], 0);
check(/(?:aa)+c/, "aaaaac", ["aaaac"], 1);

// Optional, repeated, or empty-alternative start-anchored prefixes must not pollute parkPos.
check(/(?:^zc)?a*c/, "zcad", ["c"], 1);
check(/(?:^zab)?a+b/, "zabax", ["ab"], 1);
check(/(?:^zabx|)a+b/, "zabxaax", ["ab"], 1);
check(/(?:^.*x)?a+b/, "zabxaax", ["ab"], 1);
check(/(?:^zabx)*a+b/, "zabxaax", ["ab"], 1);
check(/(?:^zxc|a*x)+c/, "zxcax", ["xc"], 1);

// Non-ASCII/emoji subjects and i/u/v/g/d flags for start-anchored prefixes.
check(/(?:^zc)?a*c/, "zcad😀", ["c"], 1);
check(/(?:^😀c)?a*c/u, "😀cad", ["c"], 2);
check(/(?:^😀c)?a*c/v, "😀cad", ["c"], 2);
check(/(?:^zab)?a+b/i, "ZABax", ["AB"], 1);
{
	const re = /(?:^zc)?a*c/g;
	const first = re.exec("zcad");
	assert.compareArray(Array.from(first), ["c"]);
	assert.sameValue(first.index, 1);
	assert.sameValue(re.lastIndex, 2);
	assert.sameValue(re.exec("zcad"), null);
}
{
	const r = /(?:^zc)?a*c/d.exec("zcad");
	assert.compareArray(Array.from(r), ["c"]);
	assert.sameValue(r.index, 1);
	assert.compareArray(r.indices[0], [1, 2]);
}

// Word-boundary backtracking with ASCII word boundary edges ('a' and non-word '{').
check(/[{b]+\b/, "b{{", ["b"], 0);
check(/[{b]*\b/, "b{{", ["b"], 0);
check(/[{b]+\b/, "b{{😀", ["b"], 0);
check(/[{b]*\b/, "b{{😀", ["b"], 0);
check(/[{b]+\b/u, "b{{", ["b"], 0);
check(/[\{b]+\b/v, "b{{", ["b"], 0);
check(/[{b]+\b/i, "B{{", ["B"], 0);
{
	const r = /[{b]+\b/d.exec("b{{");
	assert.compareArray(Array.from(r), ["b"]);
	assert.sameValue(r.index, 0);
	assert.compareArray(r.indices[0], [0, 1]);
}
{
	const re = /[{b]+\b/g;
	const first = re.exec("b{{ b{{");
	const second = re.exec("b{{ b{{");
	assert.sameValue(first.index, 0);
	assert.sameValue(second.index, 4);
	assert.sameValue(re.exec("b{{ b{{"), null);
}
check(/a+\b/, "aaa!", ["aaa"], 0);
check(/a*\b/, "aaa!", ["aaa"], 0);
check(/[a-z]+\b/, "aaa!", ["aaa"], 0);

// Long non-matching runs stay linear (would time out at O(n^2)), and long starLong inputs
// preserve prefix and word-boundary semantics.
const spaces = "x" + " ".repeat(1 << 18) + "x";
assert.sameValue(/^y|\s*$/.exec(spaces).index, spaces.length);

const letters = "a".repeat(1 << 18);
assert.sameValue(/^foo|a+b/.exec("x" + letters + "!"), null);
assert.sameValue(/a+(9)\1/.exec(letters + "9!"), null);
assert.sameValue(/[a-z]+\d/.exec(letters + "!"), null);
assert.sameValue(/\b\w+\b\W/.exec("!" + letters), null);
assert.sameValue(/[^\n]+\n/.exec(letters), null);
assert.sameValue(/a+\b\w/.exec(letters), null);

check(/(?:^zc)?a*c/, "zc" + "a".repeat(30000) + "d", ["c"], 1);
check(/(?:^zc)?a*c/, "zc" + letters + "d", ["c"], 1);
check(/(?:^zc)?a*c/, "zc" + letters + "😀", ["c"], 1);
check(/[{b]+\b/, "b" + "{".repeat(1 << 18), ["b"], 0);

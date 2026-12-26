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

// Long non-matching runs stay linear (would time out at O(n^2)).
const spaces = "x" + " ".repeat(1 << 18) + "x";
assert.sameValue(/^y|\s*$/.exec(spaces).index, spaces.length);

const letters = "a".repeat(1 << 18);
assert.sameValue(/a+(9)\1/.exec(letters + "9!"), null);
assert.sameValue(/[a-z]+\d/.exec(letters + "!"), null);
assert.sameValue(/\b\w+\b\W/.exec("!" + letters), null);
assert.sameValue(/[^\n]+\n/.exec(letters), null);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Non-ASCII string .length on short, medium, long, and sliced strings across cold and warm reads"
---*/

function getLen(s) {
	return s.length;
}

function sumLengths(list) {
	let total = 0;
	for (let i = 0; i < list.length; i++) {
		total += list[i].length;
	}
	return total;
}

const short2 = "é"; // 2 UTF-8 bytes, 1 UTF-16 code unit
const shortEmoji = "\u{1F600}"; // 4 UTF-8 bytes, 2 UTF-16 code units
const shortCJK = "日本語"; // 9 UTF-8 bytes, 3 UTF-16 code units (> 8 bytes)
const medium = "αβγδεζηθικλμνξοπ"; // 32 UTF-8 bytes, 16 UTF-16 code units
const longBase = "あいうえお\u{1F600}abc".repeat(20); // > 32 bytes, cached in stringMeta
const veryLong = "漢字テスト\u{1F680}xyz".repeat(800); // > 4096 bytes

const sliceNonASCII = longBase.slice(5, 45);
const sliceVeryLong = veryLong.slice(100, 3100);
const sliceASCIIPart = ("abcdef".repeat(20) + "é").slice(0, 80);

const cases = [
	[short2, 1],
	[shortEmoji, 2],
	[shortCJK, 3],
	[medium, 16],
	[longBase, 200],
	[veryLong, 8000],
	[sliceNonASCII, 40],
	[sliceVeryLong, 3000],
	[sliceASCIIPart, 80],
];

const strs = cases.map((c) => c[0]);
const expected = cases.map((c) => c[1]);
const expectedSum = expected.reduce((a, b) => a + b, 0);

// Run multiple passes to cover both initial cache population and cached warm reads.
for (let pass = 0; pass < 4; pass++) {
	for (let i = 0; i < cases.length; i++) {
		assert.sameValue(getLen(strs[i]), expected[i], "pass " + pass + " index " + i);
	}
	assert.sameValue(sumLengths(strs), expectedSum, "fused length sum pass " + pass);
}

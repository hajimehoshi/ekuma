// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "String.raw and String.prototype.concat preserve joined surrogate pairs across many parts"
---*/

// 1. String.prototype.concat with > 16 parts joining surrogate pairs at every boundary.
{
	const count = 200;
	const parts = [];
	for (let i = 0; i < count; i++) {
		parts.push("\uDC00\uD800");
	}
	const res = "".concat(...parts);
	assert.sameValue(res.length, count * 2, "concat length");
	assert.sameValue(res.charCodeAt(0), 0xDC00, "concat leading low surrogate");
	assert.sameValue(res.charCodeAt(res.length - 1), 0xD800, "concat trailing high surrogate");
	for (let i = 1; i < res.length - 1; i += 2) {
		assert.sameValue(res.codePointAt(i), 0x10000, "concat joined pair at " + i);
	}
}

// 2. String.prototype.concat with alternating high/low surrogates and empty strings interspersed.
{
	const pairs = 100;
	const parts = [];
	for (let i = 0; i < pairs; i++) {
		parts.push("\uD83D", "", "\uDE00");
	}
	const res = "".concat(...parts);
	assert.sameValue(res, "\u{1F600}".repeat(pairs), "concat alternating surrogates with empties");
	assert.sameValue(res.isWellFormed(), true, "concat alternating surrogates is well-formed");
}

// 3. String.raw with > 16 raw segments and substitutions joining surrogate pairs.
{
	const count = 200;
	const raw = [];
	const subs = [];
	for (let i = 0; i < count; i++) {
		raw.push("\uD83D");
		if (i + 1 < count) {
			subs.push("\uDE00");
		}
	}
	const res = String.raw({ raw }, ...subs);
	assert.sameValue(res.length, count * 2 - 1, "String.raw length");
	for (let i = 0; i < count - 1; i++) {
		assert.sameValue(res.codePointAt(i * 2), 0x1F600, "String.raw joined pair at " + i);
	}
	assert.sameValue(res.charCodeAt(res.length - 1), 0xD83D, "String.raw trailing high surrogate");
}

// 4. String.raw with empty raw segments between joining surrogates.
{
	const raw = [];
	const subs = [];
	for (let i = 0; i < 40; i++) {
		raw.push("\uD800", "");
		subs.push("", "\uDC00");
	}
	raw.push("");
	const res = String.raw({ raw }, ...subs);
	assert.sameValue(res, "\u{10000}".repeat(40), "String.raw with empties between surrogates");
	assert.sameValue(res.isWellFormed(), true, "String.raw with empties is well-formed");
}

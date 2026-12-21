// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Word and grapheme indices count UTF-16 units across scripts and lone surrogates"
---*/

const words = new Intl.Segmenter(undefined, {granularity: "word"});
const parts = [...words.segment("😀เด็กๆกำลังเล่น，我研究生命起源。")];
assert.compareArray(parts.map(p => p.index), [0, 2, 7, 12, 16, 17, 18, 20, 22, 24]);
assert.compareArray(parts.map(p => p.segment), ["😀", "เด็กๆ", "กำลัง", "เล่น", "，", "我", "研究", "生命", "起源", "。"]);

const segments = new Intl.Segmenter("en", {granularity: "word"}).segment("a 😀b");
const item = segments.containing(3);
assert.sameValue(item.segment, "😀");
assert.sameValue(item.index, 2);
assert.sameValue(item.isWordLike, false);
assert.sameValue([...segments].length, 4);

const input = "a😀\uD800b";
const graphemes = [...new Intl.Segmenter("en", {granularity: "grapheme"}).segment(input)];
assert.compareArray(graphemes.map(p => p.segment), ["a", "😀", "\uD800", "b"]);
assert.compareArray(graphemes.map(p => p.index), [0, 1, 3, 4]);
for (const part of graphemes) assert.sameValue(part.input, input);

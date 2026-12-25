// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "the high and the low surrogate at the ends of two long elements join into a pair when nothing separates them"
---*/

const long = "あ".repeat(30000);
const list = new Intl.ListFormat("ja", { type: "unit", style: "narrow" });
assert.sameValue(list.format([long + "\uD800", "\uDC00" + long]), long + "\uD800\uDC00" + long);

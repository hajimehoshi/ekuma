// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "String.prototype.concat and String.raw join a high and a low surrogate that an empty string separates"
---*/

const concatenated = "\uD800".concat("", "\uDE00");
assert.sameValue(concatenated, "\u{10200}");
assert.sameValue(concatenated.isWellFormed(), true);
const raw = String.raw({ raw: ["\uD800", "\uDE00"] }, "");
assert.sameValue(raw, "\u{10200}");
assert.sameValue(raw.isWellFormed(), true);

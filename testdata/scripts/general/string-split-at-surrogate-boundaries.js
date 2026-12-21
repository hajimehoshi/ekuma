// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "string split at surrogate boundaries"
flags: [noStrict]
---*/

assert.compareArray("😀".split("\ud83d"), ["", "\ude00"]);
assert.compareArray("😀".split("\ude00"), ["\ud83d", ""]);
assert.compareArray("😀x😀".split("\ude00x\ud83d"), ["\ud83d", "\ude00"]);
assert.compareArray("😀😀".split("\ud83d", 2), ["", "\ude00"]);

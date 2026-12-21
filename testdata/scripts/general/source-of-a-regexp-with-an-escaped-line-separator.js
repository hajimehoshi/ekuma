// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "source of a RegExp with an escaped line separator"
flags: [noStrict]
---*/

var r = RegExp("\\\u2028");
assert.sameValue(r.source, "\\u2028");
assert.sameValue(RegExp("\\\u2029").source, "\\u2029");
assert.sameValue(eval("/" + r.source + "/").test("\u2028"), true);

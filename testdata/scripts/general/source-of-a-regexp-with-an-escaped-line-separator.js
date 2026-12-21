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

for (const [separator, escape] of [["\u2028", "\\u2028"], ["\u2029", "\\u2029"]]) {
	for (const length of [65534, 65535]) {
		const prefix = "a".repeat(length);
		const re = new RegExp(prefix + separator);
		assert.sameValue(re.source, prefix + escape);
		assert.sameValue((0, eval)(re.toString()).source, prefix + escape);
	}
}

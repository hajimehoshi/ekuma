// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "RegExp.escape escapes a leading letter or digit, syntax characters, other punctuators, white space and lone surrogates"
---*/

function hex(c) {
	const code = c.charCodeAt(0);
	return code <= 0xFF ? "\\x" + code.toString(16).padStart(2, "0") : "\\u" + code.toString(16).padStart(4, "0");
}
const controls = { "\t": "\\t", "\n": "\\n", "\v": "\\v", "\f": "\\f", "\r": "\\r" };
// The specification steps for a single code point.
function escapeOne(c, first) {
	if (first && /[0-9A-Za-z]/.test(c)) return hex(c);
	if ("^$\\.*+?()[]{}|/".includes(c)) return "\\" + c;
	if (Object.hasOwn(controls, c)) return controls[c];
	return ",-=<>#&!%:;@~'`\"".includes(c) || /\s/.test(c) ? hex(c) : c;
}
for (let code = 0; code <= 0xFF; code++) {
	const c = String.fromCharCode(code);
	assert.sameValue(RegExp.escape(c), escapeOne(c, true), "U+" + code.toString(16));
	assert.sameValue(RegExp.escape("_" + c), "_" + escapeOne(c, false), "U+" + code.toString(16) + " after _");
}

for (const [text, want] of [
	["", ""],
	["_identifier_123", "_identifier_123"],
	["日本語abc123_XYZ", "日本語abc123_XYZ"],
	["0abc", "\\x30abc"],
	["Z_9", "\\x5a_9"],
	["a123", "\\x61123"],
	["_a123", "_a123"],
	["^$\\.*+?()[]{}|/", "\\^\\$\\\\\\.\\*\\+\\?\\(\\)\\[\\]\\{\\}\\|\\/"],
	[",-=<>#&!%:;@~'`\"", "\\x2c\\x2d\\x3d\\x3c\\x3e\\x23\\x26\\x21\\x25\\x3a\\x3b\\x40\\x7e\\x27\\x60\\x22"],
	["\0\x07\b\t\n\v\f\r\x1f\x7f", "\0\x07\b\\t\\n\\v\\f\\r\x1f\x7f"],
	["\u0085\u00a0\u1680\u2000\u200a\u2028\u2029\u202f\u205f\u3000\ufeff", "\u0085\\xa0\\u1680\\u2000\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000\\ufeff"],
	["\ud800_\udbff_\udc00_\udfff", "\\ud800_\\udbff_\\udc00_\\udfff"],
	["\udc00\ud800", "\\udc00\\ud800"],
	["😀𝄞𠮷_abc123", "😀𝄞𠮷_abc123"],
	["😀\ud800 \udc00𝄞", "😀\\ud800\\x20\\udc00𝄞"],
	["https://example.com/path?a=1&b=[2]", "\\x68ttps\\x3a\\/\\/example\\.com\\/path\\?a\\x3d1\\x26b\\x3d\\[2\\]"],
]) {
	assert.sameValue(RegExp.escape(text), want);
}

for (const value of [undefined, null, 123, true, {}, /a/, Symbol()]) {
	assert.throws(TypeError, () => RegExp.escape(value));
}

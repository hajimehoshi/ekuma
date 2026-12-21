// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "buffer boundary assertions handle multiline modifiers, final CRLF, non-ASCII subjects, and lookbehinds"
---*/

// Modifiers do not alter \A, \z, or \Z.
assert.sameValue(/(?m:\A)foo/u.test("foo\nbar"), true);
assert.sameValue(/(?m:\A)bar/u.test("foo\nbar"), false);
assert.sameValue(/foo(?m:\z)/u.test("foo\nbar"), false);
assert.sameValue(/bar(?m:\z)/u.test("foo\nbar"), true);
assert.sameValue(/foo(?m:\Z)/u.test("foo\nbar"), false);
assert.sameValue(/bar(?m:\Z)/u.test("foo\nbar\r\n"), true);

// Mixing buffer boundaries and multiline anchors.
var mixed = /\Afoo|^bar$|baz\z/um;
assert.sameValue(mixed.test("foo\n"), true);
assert.sameValue(mixed.test("\nfoo"), false);
assert.sameValue(mixed.test("\nbar\n"), true);
assert.sameValue(mixed.test("\nbaz"), true);
assert.sameValue(mixed.test("baz\n"), false);

// Start-anchor optimization with \A in multiline mode and alternations.
var anchored = /\Afoo|\Abar/um;
assert.sameValue(anchored.test("foo"), true);
assert.sameValue(anchored.test("bar"), true);
assert.sameValue(anchored.test("\nfoo"), false);
assert.sameValue(anchored.test("\nbar"), false);

// Global matches of \Z around final CRLF and non-ASCII line terminators.
assert.compareArray(
  Array.from("a\r\n".matchAll(/\Z/ug), function (m) { return m.index; }),
  [1, 2, 3]
);
assert.compareArray(
  Array.from("a\u2028".matchAll(/\Z/ug), function (m) { return m.index; }),
  [1, 2]
);
assert.compareArray(
  Array.from("a\u2029".matchAll(/\Z/ug), function (m) { return m.index; }),
  [1, 2]
);

// Non-ASCII subjects (4-byte UTF-8 supplementary characters and 3-byte LS/PS).
assert.sameValue(/\A😀/um.test("😀\nx"), true);
assert.sameValue(/\A😀/um.test("\n😀"), false);
assert.sameValue(/😀\z/um.test("x\n😀"), true);
assert.sameValue(/😀\z/um.test("😀\u2028"), false);
assert.sameValue(/😀\Z/um.test("😀"), true);
assert.sameValue(/😀\Z/um.test("😀\n"), true);
assert.sameValue(/😀\Z/um.test("😀\r\n"), true);
assert.sameValue(/😀\Z/um.test("😀\u2028"), true);
assert.sameValue(/😀\Z/um.test("😀\u2029"), true);
assert.sameValue(/😀\Z/um.test("😀\u2028\n"), false);
assert.sameValue(/😀\Z/um.test("😀\r\u2028"), false);
assert.sameValue(/😀\r\Z\n/u.test("😀\r\n"), true);

// Backward matching (lookbehind) on ASCII and non-ASCII subjects.
assert.sameValue(/(?<=\Z\r\n)/u.test("\r\n"), true);
assert.sameValue(/(?<=\Z\r\n)/u.test("\r\nx"), false);
assert.sameValue(/(?<=\Z\u2028)/u.test("\u2028"), true);
assert.sameValue(/(?<=😀\Z)[^]/u.exec("😀\u2028")[0], "\u2028");
assert.sameValue(/(?<=😀\Z)[^]/u.exec("😀\r\n")[0], "\r");
assert.sameValue(/(?<=\A😀)x/um.test("😀x"), true);
assert.sameValue(/(?<=\A😀)x/um.test("\n😀x"), false);
assert.sameValue(/(?<=😀\z)/um.test("x\n😀"), true);
assert.sameValue(/(?<=😀\z)/um.test("😀\n"), false);

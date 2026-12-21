// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "base64 and hex decoding around whole chunks"
flags: [noStrict]
---*/

function r(f) { try { return f(); } catch (e) { return e.name; } }
var a = new Uint8Array(4), b = new Uint8Array(8);
assert.compareArray(Uint8Array.fromBase64("AQID BAUG\nBw=="), [1, 2, 3, 4, 5, 6, 7]);
assert.compareArray(Uint8Array.fromBase64("AQIDBA-_", {alphabet: "base64url"}), [1, 2, 3, 4, 15, 191]);
var r1 = a.setFromBase64("AQIDBAUG");
assert.sameValue(r1.read, 4);
assert.sameValue(r1.written, 3);
assert.compareArray(a, [1, 2, 3, 0]);
assert.sameValue(r(() => b.setFromBase64("AQIDBAUG*AAA")), "SyntaxError");
assert.compareArray(b, [1, 2, 3, 4, 5, 6, 0, 0]);
assert.compareArray(Uint8Array.fromBase64("AQIDBA", {lastChunkHandling: "stop-before-partial"}), [1, 2, 3]);
assert.compareArray(Uint8Array.fromHex("00ff10Ab"), [0, 255, 16, 171]);
var r2 = a.setFromHex("0102030405");
assert.sameValue(r2.read, 8);
assert.sameValue(r2.written, 4);
assert.sameValue(r(() => a.setFromHex("0102zz")), "SyntaxError");
assert.compareArray(a, [1, 2, 3, 4]);

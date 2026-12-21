// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "a block-level function of sloppy code gets no global variable on a non-extensible global object"
flags: [noStrict]
---*/

Object.preventExtensions(globalThis);
$262.evalScript('{ function g() {} assert.sameValue(typeof g, "function"); } assert.sameValue(typeof g, "undefined");');

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "the value that the default of a parameter computes first is not visible in the arguments of the running call"
flags: [noStrict]
---*/

function f1(a = (1 && f1.arguments[0])) { return a; }
function f2(a = (1, f2.arguments[0])) { return a; }
assert.sameValue(f1(), undefined);
assert.sameValue(f2(), undefined);

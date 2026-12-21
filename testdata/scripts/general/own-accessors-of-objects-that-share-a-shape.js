// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "own accessors of objects that share a shape"
flags: [noStrict]
---*/

function make(d) { return { get x() { return d; }, set x(v) { d += v; } }; }
function read(o) { return o.x; }
for (var d = 0; d < 2; d++) { var o = make(d); o.x = 10; assert.sameValue(read(o), 10 + d); }
Object.defineProperty(o, "x", { get() { return "new"; } });
assert.sameValue(read(o), "new");
Object.defineProperty(o, "x", { get: undefined });
assert.sameValue(read(o), undefined);

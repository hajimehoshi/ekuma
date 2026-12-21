// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "properties"
flags: [noStrict]
---*/

// The context gets metadata with CreateDataPropertyOrThrow after addInitializer,
// and the class gets it as a writable, non-enumerable, configurable property.
var ctx;
@((v, c) => { ctx = c; })
class C {}
var m = C[Symbol.metadata], d = Object.getOwnPropertyDescriptor(C, Symbol.metadata);
var cd = Object.getOwnPropertyDescriptor(ctx, "metadata");
assert.compareArray(Object.keys(ctx), ["kind", "name", "addInitializer", "metadata"]);
assert.sameValue(cd.value === m, true);
assert.sameValue(cd.writable, true);
assert.sameValue(cd.enumerable, true);
assert.sameValue(cd.configurable, true);
assert.sameValue(d.writable, true);
assert.sameValue(d.enumerable, false);
assert.sameValue(d.configurable, true);
assert.sameValue(Object.getPrototypeOf(m), null);
assert.sameValue(Reflect.ownKeys(m).length, 0);

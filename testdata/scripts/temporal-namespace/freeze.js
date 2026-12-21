// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "freeze"
flags: [noStrict]
---*/

Object.freeze(Temporal);
assert.sameValue(Object.isFrozen(Temporal), true);
assert.sameValue(typeof Temporal.Instant, "function");

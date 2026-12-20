// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: In-loop super() preserves base and derived constructor frames in Error.prototype.stack when the base constructor throws.
---*/

class ThrowingBase {
  constructor() {
    throw new Error("boom");
  }
}
class ThrowingDerived extends ThrowingBase {
  constructor() {
    super();
  }
}
var stack = "";
try {
  new ThrowingDerived();
} catch (e) {
  stack = String(e.stack);
}
assert.sameValue(stack.indexOf("ThrowingBase") >= 0, true);
assert.sameValue(stack.indexOf("ThrowingDerived") >= 0, true);

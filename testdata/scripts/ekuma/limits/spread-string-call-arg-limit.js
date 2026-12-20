// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: Spreading a string primitive in a call exceeding MaxCallArgs throws a RangeError.
---*/

function id() {
  return arguments.length;
}
var huge = "a".repeat((1 << 24) + 1);
var threw = false;
try {
  id(...huge);
} catch (e) {
  threw = e instanceof RangeError;
}
assert.sameValue(threw, true);

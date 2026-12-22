// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Annex B block function inside catch(x) assigns to enclosing var x"
flags: [noStrict]
---*/

function f() {
  var x = 1;
  var get = () => x;
  try {
    throw 2;
  } catch (x) {
    {
      function x() { return 3; }
    }
  }
  assert.sameValue(typeof x, "function");
  assert.sameValue(x(), 3);
  assert.sameValue(get(), x);
}

f();

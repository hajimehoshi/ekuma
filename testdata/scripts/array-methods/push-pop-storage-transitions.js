// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.prototype.push and pop preserve values across packed-int, packed-float, and boxed storage transitions and repeated presized growth"
---*/

function pushAndPopInts(count) {
  var a = [];
  for (var i = 0; i < count; i++) {
    assert.sameValue(a.push(i), i + 1);
  }
  var sum = 0;
  for (var i = count - 1; i >= 0; i--) {
    var v = a.pop();
    assert.sameValue(v, i);
    sum += v;
  }
  assert.sameValue(a.pop(), undefined);
  assert.sameValue(a.length, 0);
  return sum;
}

// Run multiple times to exercise pushSizeHint presizing across checkpoints.
for (var r = 0; r < 5; r++) {
  assert.sameValue(pushAndPopInts(500), 500 * 499 / 2);
}

// Transition packed-int -> packed-float -> boxed via push, then pop all back.
function testTransitions() {
  var a = [];
  for (var i = 0; i < 20; i++) {
    a.push(i);
  }
  assert.sameValue(a.push(-0), 21);
  assert.sameValue(a.push(1.5), 22);
  assert.sameValue(a.push(2147483648), 23);
  assert.sameValue(a.push("str"), 24);
  var obj = {k: 1};
  assert.sameValue(a.push(obj), 25);

  assert.sameValue(a.pop(), obj);
  assert.sameValue(a.pop(), "str");
  assert.sameValue(a.pop(), 2147483648);
  assert.sameValue(a.pop(), 1.5);
  assert.sameValue(Object.is(a.pop(), -0), true);
  assert.sameValue(a.pop(), 19);
  assert.sameValue(a.length, 19);
}

for (var r = 0; r < 4; r++) {
  testTransitions();
}

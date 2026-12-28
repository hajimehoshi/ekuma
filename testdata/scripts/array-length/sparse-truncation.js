// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Multi-step sparse array truncation handles small and large shrink deltas and non-configurable elements"
---*/

var strict = (function () { return this === undefined; })();

// Small shrink delta (<= 16) with holes, configurable elements, and non-configurable clamping.
{
  var a = [];
  a[100000] = "a";
  a[99998] = "b";
  a[99995] = "c";
  a[99990] = "keep";

  a.length = 99996;
  assert.sameValue(a.length, 99996);
  assert.sameValue(100000 in a, false);
  assert.sameValue(99998 in a, false);
  assert.sameValue(a[99995], "c");
  assert.sameValue(a[99990], "keep");

  Object.defineProperty(a, 99993, { value: "fixed", configurable: false, writable: true });
  if (strict) {
    assert.throws(TypeError, function () { a.length = 99990; });
  } else {
    a.length = 99990;
  }
  assert.sameValue(a.length, 99994);
  assert.sameValue(99995 in a, false);
  assert.sameValue(a[99993], "fixed");
  assert.sameValue(a[99990], "keep");
}

// Large shrink delta (> 16) with sparse elements up to 2^32 - 2 and non-configurable clamping.
{
  var maxIdx = 4294967294;
  var b = [];
  b[0] = "zero";
  b[50000] = "mid";
  b[1000000] = "high";
  b[maxIdx] = "max";
  Object.defineProperty(b, 50000, { value: "mid", configurable: false, writable: true });

  if (strict) {
    assert.throws(TypeError, function () { b.length = 0; });
  } else {
    b.length = 0;
  }
  assert.sameValue(b.length, 50001);
  assert.sameValue(maxIdx in b, false);
  assert.sameValue(1000000 in b, false);
  assert.sameValue(b[50000], "mid");
  assert.sameValue(b[0], "zero");
}

// Large shrink delta down to 0 removes all configurable sparse indices including 0.
{
  var c = [];
  c[0] = "zero";
  c[100000] = "ten";
  c[200000] = "twenty";
  c.length = 0;
  assert.sameValue(c.length, 0);
  assert.sameValue(0 in c, false);
  assert.sameValue(100000 in c, false);
  assert.sameValue(200000 in c, false);
}

// Repeated multi-step truncations across a large sparse array.
{
  var d = [];
  for (var i = 0; i < 2000; i++) {
    d[100000 + i * 2] = i;
  }
  while (d.length > 100000) {
    d.length = Math.max(100000, d.length - 2);
  }
  assert.sameValue(d.length, 100000);
  assert.sameValue(100000 in d, false);
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: JSON.stringify fails fast with RangeError for array-like proxies with oversized length
---*/

for (const length of [1e40, 2 ** 53 - 1]) {
  let elementGets = 0;
  const proxy = new Proxy([], {
    get(target, prop) {
      if (prop === "length") {
        return length;
      }
      if (prop === "toJSON") {
        return undefined;
      }
      elementGets++;
      return 0;
    },
  });

  assert.throws(RangeError, function () {
    JSON.stringify([proxy]);
  });
  assert.throws(RangeError, function () {
    JSON.stringify([proxy], null, 2);
  });
  assert.sameValue(elementGets, 0);
}

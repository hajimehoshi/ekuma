/*---
description: Sparse private-shape arrays with dense prefix handle shift, unshift, splice, copyWithin, and re-entrant mutations from accessors and prototype proxies.
---*/

function makeSparseWithDenseZero(count) {
  var a = [];
  for (var i = 0; i < count; i++) {
    a[i * 1000] = i + 1;
  }
  return a;
}

// shift, unshift, splice, and copyWithin across > 64 sparse indices (multiple B-tree leaves).
(function () {
  var a = makeSparseWithDenseZero(150);
  assert.sameValue(a.shift(), 1);
  assert.sameValue(a.length, 149000);
  assert.sameValue(0 in a, false);
  assert.sameValue(a[999], 2);
  assert.sameValue(a[148999], 150);

  assert.sameValue(a.unshift(42), 149001);
  assert.sameValue(a[0], 42);
  assert.sameValue(a[1000], 2);
  assert.sameValue(a[149000], 150);

  var removed = a.splice(0, 1);
  assert.compareArray(removed, [42]);
  assert.sameValue(a.length, 149000);
  assert.sameValue(0 in a, false);
  assert.sameValue(a[999], 2);

  var inserted = a.splice(0, 0, 99);
  assert.compareArray(inserted, []);
  assert.sameValue(a.length, 149001);
  assert.sameValue(a[0], 99);
  assert.sameValue(a[1000], 2);

  a.copyWithin(0, 1);
  assert.sameValue(0 in a, false);
  assert.sameValue(a[999], 2);
  assert.sameValue(a[148999], 150);
  assert.sameValue(a[149000], 150);
})();

// Accessor mutating the array mid-shift (adding and deleting sparse indices).
(function () {
  var a = makeSparseWithDenseZero(100);
  var hits = 0;
  Object.defineProperty(a, 50000, {
    get: function () {
      hits++;
      a[50500] = 777;
      delete a[60000];
      return 500;
    },
    configurable: true,
    enumerable: true,
  });
  assert.sameValue(a.shift(), 1);
  assert.sameValue(hits, 1);
  assert.sameValue(a[49999], 500);
  assert.sameValue(a[50499], 777);
  assert.sameValue(59999 in a, false);
  assert.sameValue(a[60999], 62);
})();

// Accessor mutating the array mid-unshift (backward walk).
(function () {
  var a = makeSparseWithDenseZero(100);
  var hits = 0;
  Object.defineProperty(a, 50000, {
    get: function () {
      hits++;
      a[49500] = 888;
      delete a[40000];
      return 600;
    },
    configurable: true,
    enumerable: true,
  });
  assert.sameValue(a.unshift(10), 99002);
  assert.sameValue(hits, 1);
  assert.sameValue(a[0], 10);
  assert.sameValue(a[1], 1);
  assert.sameValue(a[50001], 600);
  assert.sameValue(a[49501], 888);
  assert.sameValue(40001 in a, false);
  assert.sameValue(a[39001], 40);
})();

// Proxy in prototype chain observing and mutating sparse array during splice.
(function () {
  var a = makeSparseWithDenseZero(100);
  var protoCalls = 0;
  var proxyProto = new Proxy(Array.prototype, {
    has: function (target, prop) {
      if (prop === "500") {
        protoCalls++;
        a[1500] = 333;
        return true;
      }
      return Reflect.has(target, prop);
    },
    get: function (target, prop, receiver) {
      if (prop === "500") {
        return 444;
      }
      return Reflect.get(target, prop, receiver);
    },
  });
  Object.setPrototypeOf(a, proxyProto);
  a.splice(0, 1);
  assert.sameValue(protoCalls >= 1, true);
  assert.sameValue(a[499], 444);
  assert.sameValue(a[1499], 333);
  assert.sameValue(a[999], 2);
})();

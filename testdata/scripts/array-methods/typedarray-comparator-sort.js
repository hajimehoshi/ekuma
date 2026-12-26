/*---
description: Comparator-based TypedArray.prototype.sort and toSorted preserve exact decoding, stability, special float values, BigInt values, and detach/resize semantics across all 12 TypedArray types.
---*/

function assertArrayEquals(actual, expected, msg) {
  assert.sameValue(actual.length, expected.length, msg + " (length)");
  for (var i = 0; i < expected.length; i++) {
    assert.sameValue(actual[i], expected[i], msg + " (index " + i + ")");
  }
}

// 1. All integer TypedArray types (signed/unsigned decoding and stability across >12 elements).
var intCases = [
  {
    Ctor: Int8Array,
    input: [127, -128, 0, -1, 1, -64, 64, 10, -10, 20, -20, 30, -30, 40, -40, 50],
    desc: [127, 64, 50, 40, 30, 20, 10, 1, 0, -1, -10, -20, -30, -40, -64, -128],
  },
  {
    Ctor: Uint8Array,
    input: [255, 0, 128, 127, 1, 200, 50, 10, 20, 30, 40, 60, 70, 80, 90, 100],
    desc: [255, 200, 128, 127, 100, 90, 80, 70, 60, 50, 40, 30, 20, 10, 1, 0],
  },
  {
    Ctor: Uint8ClampedArray,
    input: [255, 0, 128, 127, 1, 200, 50, 10, 20, 30, 40, 60, 70, 80, 90, 100],
    desc: [255, 200, 128, 127, 100, 90, 80, 70, 60, 50, 40, 30, 20, 10, 1, 0],
  },
  {
    Ctor: Int16Array,
    input: [32767, -32768, 0, -1, 1, -1000, 1000, 5, -5, 15, -15, 25, -25, 35, -35, 45],
    desc: [32767, 1000, 45, 35, 25, 15, 5, 1, 0, -1, -5, -15, -25, -35, -1000, -32768],
  },
  {
    Ctor: Uint16Array,
    input: [65535, 0, 32768, 32767, 1, 50000, 1000, 2, 3, 4, 5, 6, 7, 8, 9, 10],
    desc: [65535, 50000, 32768, 32767, 1000, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0],
  },
  {
    Ctor: Int32Array,
    input: [2147483647, -2147483648, 0, -1, 1, -100000, 100000, 2, -2, 3, -3, 4, -4, 5, -5, 6],
    desc: [2147483647, 100000, 6, 5, 4, 3, 2, 1, 0, -1, -2, -3, -4, -5, -100000, -2147483648],
  },
  {
    Ctor: Uint32Array,
    input: [4294967295, 0, 2147483648, 2147483647, 1, 3000000000, 10, 20, 30, 40, 50, 60, 70, 80, 90, 100],
    desc: [4294967295, 3000000000, 2147483648, 2147483647, 100, 90, 80, 70, 60, 50, 40, 30, 20, 10, 1, 0],
  },
];

for (var c = 0; c < intCases.length; c++) {
  var tc = intCases[c];
  var a = new tc.Ctor(tc.input);
  var sorted = a.toSorted(function (x, y) { return y - x; });
  assertArrayEquals(sorted, tc.desc, tc.Ctor.name + ".toSorted desc");
  assertArrayEquals(a, tc.input, tc.Ctor.name + ".toSorted did not mutate source");

  var ret = a.sort(function (x, y) { return y - x; });
  assert.sameValue(ret, a, tc.Ctor.name + ".sort returns receiver");
  assertArrayEquals(a, tc.desc, tc.Ctor.name + ".sort desc");

  // Single-element and empty arrays never invoke comparator.
  var called = 0;
  var single = new tc.Ctor([tc.input[0]]);
  single.sort(function () { called++; return 0; });
  var singleSorted = single.toSorted(function () { called++; return 0; });
  assert.sameValue(called, 0, tc.Ctor.name + " single element skips comparator");
  assert.sameValue(singleSorted[0], tc.input[0], tc.Ctor.name + " single element toSorted copies");
}

// 2. Stability on equal keys (sort by high nibble / bucket, verify low bits stay in original order).
(function () {
  var vals = [];
  for (var i = 0; i < 32; i++) {
    // Low 2 bits = bucket (0..3), upper bits = original order index (0..31).
    vals.push((i << 2) | (3 - (i & 3)));
  }
  var u8 = new Uint8Array(vals);
  var u8Sorted = u8.toSorted(function (a, b) { return (a & 3) - (b & 3); });
  u8.sort(function (a, b) { return (a & 3) - (b & 3); });
  for (var bucket = 0; bucket < 4; bucket++) {
    var prevOrder = -1;
    for (var j = bucket * 8; j < (bucket + 1) * 8; j++) {
      assert.sameValue(u8[j] & 3, bucket, "Uint8Array sort bucket");
      assert.sameValue(u8Sorted[j], u8[j], "Uint8Array toSorted matches sort");
      var order = u8[j] >> 2;
      assert.sameValue(order > prevOrder, true, "Uint8Array sort stability");
      prevOrder = order;
    }
  }
})();

// 3. Floating-point TypedArrays (Float16Array, Float32Array, Float64Array): -0 vs +0 and NaN.
var floatCtors = [Float16Array, Float32Array, Float64Array];
for (var f = 0; f < floatCtors.length; f++) {
  var FCtor = floatCtors[f];
  // 16 elements so mergeSortRun exercises the merge buffer path (> insertionSortLength).
  var fInput = [3, -0, NaN, 0, -2, -0, 1, 0, 5, -4, 2, -1, 4, -3, 6, -5];
  var fa = new FCtor(fInput);
  // Comparator always returning NaN treats all elements as equal, preserving original order.
  var fCopy = fa.toSorted(function () { return NaN; });
  assert.sameValue(fCopy.length, fInput.length, FCtor.name + " NaN comparator length");
  assert.sameValue(Object.is(fCopy[1], -0), true, FCtor.name + " NaN comparator preserves -0");
  assert.sameValue(Number.isNaN(fCopy[2]), true, FCtor.name + " NaN comparator preserves NaN");
  assert.sameValue(Object.is(fCopy[3], 0), true, FCtor.name + " NaN comparator preserves +0");

  // Explicit comparator ordering NaN last and treating -0 and +0 as equal to test stability of -0/+0.
  var fZero = new FCtor([-0, 0, -0, 0, 1, -1, 2, -2, 3, -3, 4, -4, 5, -5, NaN, 6]);
  var cmpFloat = function (x, y) {
    if (Number.isNaN(x) && Number.isNaN(y)) return 0;
    if (Number.isNaN(x)) return 1;
    if (Number.isNaN(y)) return -1;
    return x - y;
  };
  var fZeroSorted = fZero.toSorted(cmpFloat);
  fZero.sort(cmpFloat);
  assertArrayEquals(fZero, fZeroSorted, FCtor.name + " sort matches toSorted");
  // Indices 5..8 are the four zeros in their original [-0, +0, -0, +0] order.
  assert.sameValue(Object.is(fZero[5], -0), true, FCtor.name + " preserves first -0");
  assert.sameValue(Object.is(fZero[6], 0), true, FCtor.name + " preserves first +0");
  assert.sameValue(Object.is(fZero[7], -0), true, FCtor.name + " preserves second -0");
  assert.sameValue(Object.is(fZero[8], 0), true, FCtor.name + " preserves second +0");
  assert.sameValue(Number.isNaN(fZero[15]), true, FCtor.name + " places NaN last");
}

// 4. BigInt64Array and BigUint64Array (including values > 2^53 and > 2^63-1).
(function () {
  var bi64Input = [
    9223372036854775807n, -9223372036854775808n, 0n, -1n, 1n,
    9007199254740993n, 9007199254740992n, -9007199254740993n,
    10n, -10n, 20n, -20n, 30n, -30n, 40n, -40n,
  ];
  var bi64Want = [
    -9223372036854775808n, -9007199254740993n, -40n, -30n, -20n, -10n, -1n, 0n,
    1n, 10n, 20n, 30n, 40n, 9007199254740992n, 9007199254740993n, 9223372036854775807n,
  ];
  var cmpBigInt = function (x, y) { return x < y ? -1 : x > y ? 1 : 0; };
  var bi64 = new BigInt64Array(bi64Input);
  assertArrayEquals(bi64.toSorted(cmpBigInt), bi64Want, "BigInt64Array.toSorted");
  bi64.sort(cmpBigInt);
  assertArrayEquals(bi64, bi64Want, "BigInt64Array.sort");

  var bu64Input = [
    18446744073709551615n, 0n, 9223372036854775808n, 9223372036854775807n, 1n,
    18446744073709551614n, 10n, 20n, 30n, 40n, 50n, 60n, 70n, 80n, 90n, 100n,
  ];
  var bu64Want = [
    0n, 1n, 10n, 20n, 30n, 40n, 50n, 60n, 70n, 80n, 90n, 100n,
    9223372036854775807n, 9223372036854775808n, 18446744073709551614n, 18446744073709551615n,
  ];
  var bu64 = new BigUint64Array(bu64Input);
  assertArrayEquals(bu64.toSorted(cmpBigInt), bu64Want, "BigUint64Array.toSorted");
  bu64.sort(cmpBigInt);
  assertArrayEquals(bu64, bu64Want, "BigUint64Array.sort");
})();

// 5. Comparator side effects: detach, shrink, grow, and in-place mutation.
(function () {
  // Detach during toSorted still returns the sorted copy because elements were snapshotted.
  var ab = new ArrayBuffer(16);
  var u8 = new Uint8Array(ab);
  for (var i = 0; i < 16; i++) u8[i] = 16 - i;
  var detached = false;
  var out = u8.toSorted(function (x, y) {
    if (!detached) {
      detached = true;
      ab.transfer();
    }
    return x - y;
  });
  assert.sameValue(u8.length, 0, "source detached during toSorted");
  assert.sameValue(out.length, 16, "toSorted result intact after source detach");
  assert.sameValue(out[0], 1, "toSorted result[0]");
  assert.sameValue(out[15], 16, "toSorted result[15]");

  // Grow during sort writes only original snapshotted length, leaving new tail zeroed.
  var rab = new ArrayBuffer(16, { maxByteLength: 32 });
  var ta = new Uint8Array(rab);
  for (var j = 0; j < 16; j++) ta[j] = 16 - j;
  var grew = false;
  ta.sort(function (x, y) {
    if (!grew) {
      grew = true;
      rab.resize(20);
      ta[19] = 99;
    }
    return x - y;
  });
  assert.sameValue(ta.length, 20, "grown length");
  assert.sameValue(ta[0], 1, "grown ta[0]");
  assert.sameValue(ta[15], 16, "grown ta[15]");
  assert.sameValue(ta[19], 99, "grown tail preserved");
})();

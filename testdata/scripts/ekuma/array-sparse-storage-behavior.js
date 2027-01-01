// Verify JS-observable behavior for holey/sparse array slice, splice,
// length truncation, power-of-two delete sparsification, spread with custom
// or shrinking iterators, and toSorted on sparse array-likes.

// 1. Holey slice, splice, and length truncation preserve holes and values.
{
  const a = [];
  for (let i = 0; i < 4096; i++) {
    a.push("v" + i);
  }
  for (let i = 0; i < 4000; i++) {
    delete a[i];
  }
  // Slice of an all-hole range >= 2048.
  const sAllHole = a.slice(0, 3000);
  assert.sameValue(sAllHole.length, 3000);
  assert.sameValue(0 in sAllHole, false);
  assert.sameValue(2999 in sAllHole, false);

  // Slice of an ultra-sparse range >= 2048.
  a[500] = "keep500";
  const sSparse = a.slice(0, 3000);
  assert.sameValue(sSparse.length, 3000);
  assert.sameValue(500 in sSparse, true);
  assert.sameValue(sSparse[500], "keep500");
  assert.sameValue(499 in sSparse, false);

  // Splice removing a large holey range and leaving a holey remainder.
  const b = [];
  for (let i = 0; i < 6000; i++) {
    b.push("x" + i);
  }
  for (let i = 0; i < 5500; i++) {
    delete b[i];
  }
  b[100] = "r100";
  b[3500] = "r3500";
  const removed = b.splice(0, 3000);
  assert.sameValue(removed.length, 3000);
  assert.sameValue(100 in removed, true);
  assert.sameValue(removed[100], "r100");
  assert.sameValue(0 in removed, false);
  assert.sameValue(b.length, 3000);
  assert.sameValue(500 in b, true);
  assert.sameValue(b[500], "r3500");
  assert.sameValue(0 in b, false);

  // Length truncation leaving an all-hole prefix >= 2048.
  const c = [];
  for (let i = 0; i < 8192; i++) {
    c.push("t" + i);
  }
  for (let i = 0; i < 4096; i++) {
    delete c[i];
  }
  c.length = 4096;
  assert.sameValue(c.length, 4096);
  assert.sameValue(0 in c, false);
  assert.sameValue(4095 in c, false);
}

// 2. Power-of-two delete sequence preserves holes and elements.
{
  const a = [];
  for (let i = 0; i < 2048; i++) {
    a.push("p" + i);
  }
  for (let i = 0; i < 2048; i++) {
    delete a[i];
  }
  assert.sameValue(a.length, 2048);
  assert.sameValue(0 in a, false);
  assert.sameValue(2047 in a, false);
}

// 3. Array spread with custom iterator or shrinking getter.
{
  const custom = new Array(4096).fill("x");
  custom[Symbol.iterator] = function* () {
    yield "a";
    yield "b";
  };
  const r1 = [...custom];
  assert.sameValue(r1.length, 2);
  assert.sameValue(r1[0], "a");
  assert.sameValue(r1[1], "b");

  const shrinking = new Array(4096).fill("y");
  delete shrinking[1];
  Object.defineProperty(Array.prototype, 1, {
    configurable: true,
    get() {
      shrinking.length = 2;
      return "shrunk";
    },
  });
  try {
    const r2 = [...shrinking];
    assert.sameValue(r2.length, 2);
    assert.sameValue(r2[0], "y");
    assert.sameValue(r2[1], "shrunk");
  } finally {
    delete Array.prototype[1];
  }
}

// 4. toSorted on sparse array-like objects.
{
  const sparseLike = { 0: 3, 1000: 1, 2000: 2, length: 2500 };
  const sorted = Array.prototype.toSorted.call(sparseLike, (a, b) => a - b);
  assert.sameValue(sorted.length, 2500);
  assert.sameValue(sorted[0], 1);
  assert.sameValue(sorted[1], 2);
  assert.sameValue(sorted[2], 3);
  assert.sameValue(3 in sorted, true);
  assert.sameValue(sorted[3], undefined);
  assert.sameValue(sorted[2499], undefined);
}

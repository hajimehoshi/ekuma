/*---
description: Map and Set iterators across interleaved compactions, early exhaustion, and clear
---*/

function compact(coll, isMap, base) {
  for (let i = 0; i < 24; i++) {
    if (isMap) {
      coll.set(base + i, base + i);
    } else {
      coll.add(base + i);
    }
  }
  for (let i = 0; i < 24; i++) {
    coll.delete(base + i);
  }
}

function testCollection(isMap) {
  const coll = isMap ? new Map() : new Set();
  for (let i = 0; i < 12; i++) {
    if (isMap) {
      coll.set(i, i * 10);
    } else {
      coll.add(i);
    }
  }

  // Create interleaved iterators separated by compactions and zero-cursor buffer compactions.
  const iters = [];
  for (let r = 0; r < 16; r++) {
    iters.push(coll.keys());
    compact(coll, isMap, 1000 + r * 64);
    if (r % 3 === 0) {
      // Extra compaction without creating an iterator creates a zero-cursor buffer generation.
      compact(coll, isMap, 5000 + r * 64);
    }
  }

  // Delete odd keys among the original entries and compact again.
  for (let i = 1; i < 12; i += 2) {
    coll.delete(i);
  }
  compact(coll, isMap, 9000);

  // Exhaust iterators in alternating (1, 0, 3, 2, ...) order while advancing others partially.
  const expected = [0, 2, 4, 6, 8, 10];
  for (let i = 0; i < iters.length; i += 2) {
    assert.compareArray(Array.from(iters[i + 1]), expected);
    assert.compareArray(Array.from(iters[i]), expected);
  }

  // Open an iterator, clear the collection, re-insert, and verify it observes only new entries.
  const afterClear = coll.keys();
  assert.sameValue(afterClear.next().value, 0);
  coll.clear();
  if (isMap) {
    coll.set(42, 420);
    coll.set(43, 430);
  } else {
    coll.add(42);
    coll.add(43);
  }
  assert.compareArray(Array.from(afterClear), [42, 43]);
}

testCollection(true);
testCollection(false);

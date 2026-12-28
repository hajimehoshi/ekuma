/*---
description: Hole skipping across array-like lengths above MaxArrayIndex (2^32 - 2) completes without hanging and preserves property and prototype semantics
flags: [module]
---*/

// Empty array-likes with huge lengths must finish in O(1) hole skips.
for (const len of [2 ** 32, 2 ** 50]) {
  const empty = { length: len };
  assert.sameValue(Array.prototype.indexOf.call(empty, 1), -1);
  assert.sameValue(Array.prototype.lastIndexOf.call(empty, 1), -1);
  assert.sameValue(Array.prototype.includes.call(empty, 1), false);
  assert.sameValue(Array.prototype.every.call(empty, () => false), true);
  assert.sameValue(Array.prototype.some.call(empty, () => true), false);

  let visits = 0;
  Array.prototype.forEach.call(empty, () => { visits++; });
  assert.sameValue(visits, 0);

  const reducedRight = Array.prototype.reduceRight.call(empty, () => {
    visits++;
    return "bad";
  }, "init");
  assert.sameValue(reducedRight, "init");
  assert.sameValue(visits, 0);

  const tail = Array.prototype.slice.call(empty, len - 4);
  assert.sameValue(tail.length, 4);
  assert.sameValue(0 in tail, false);
  assert.sameValue(3 in tail, false);
}

// concat with Symbol.isConcatSpreadable: exceeding 2^53 - 1 throws TypeError,
// and in-bounds sparse spreadable objects skip holes cleanly.
const hugeSpreadable = {
  [Symbol.isConcatSpreadable]: true,
  length: 2 ** 53 - 1,
};
assert.throws(TypeError, () => [1].concat(hugeSpreadable));

// Own properties at MaxArrayIndex + 1 (2^32 - 1), 2^40, and 2^50 - 1,
// plus non-canonical lookalike keys that must be ignored.
const boundary = 2 ** 32 - 1;
const mid = 2 ** 40;
const last = 2 ** 50 - 1;

const obj = {
  length: 2 ** 50,
  [boundary]: "boundary",
  [mid]: "mid",
  [last]: "last",
  "04294967296": "leading-zero",
  "-1": "negative",
  "9007199254740992": "above-max-safe-integer",
};

assert.sameValue(Array.prototype.indexOf.call(obj, "boundary"), boundary);
assert.sameValue(Array.prototype.indexOf.call(obj, "mid"), mid);
assert.sameValue(Array.prototype.indexOf.call(obj, "last"), last);
assert.sameValue(Array.prototype.indexOf.call(obj, "leading-zero"), -1);
assert.sameValue(Array.prototype.indexOf.call(obj, "negative"), -1);
assert.sameValue(Array.prototype.indexOf.call(obj, "above-max-safe-integer"), -1);

assert.sameValue(Array.prototype.lastIndexOf.call(obj, "last"), last);
assert.sameValue(Array.prototype.lastIndexOf.call(obj, "mid"), mid);
assert.sameValue(Array.prototype.lastIndexOf.call(obj, "boundary"), boundary);
assert.sameValue(Array.prototype.lastIndexOf.call(obj, "missing"), -1);

assert.sameValue(Array.prototype.includes.call(obj, "mid"), true);
assert.sameValue(Array.prototype.includes.call(obj, "missing"), false);

const forward = [];
Array.prototype.forEach.call(obj, (v, i) => {
  forward.push(i + ":" + v);
});
assert.compareArray(forward, [
  boundary + ":boundary",
  mid + ":mid",
  last + ":last",
]);

const backward = [];
Array.prototype.reduceRight.call(obj, (_, v, i) => {
  backward.push(i + ":" + v);
}, undefined);
assert.compareArray(backward, [
  last + ":last",
  mid + ":mid",
  boundary + ":boundary",
]);

const sliced = Array.prototype.slice.call(obj, last - 2);
assert.sameValue(sliced.length, 3);
assert.sameValue(0 in sliced, false);
assert.sameValue(1 in sliced, false);
assert.sameValue(sliced[2], "last");

// Inherited prototype properties above MaxArrayIndex and shadowing.
const proto = {
  [boundary]: "proto-boundary",
  [2 ** 45]: "proto-45",
};
const child = Object.create(proto);
child.length = 2 ** 50;
child[mid] = "child-mid";

const inheritedForward = [];
Array.prototype.forEach.call(child, (v, i) => {
  inheritedForward.push(i + ":" + v);
});
assert.compareArray(inheritedForward, [
  boundary + ":proto-boundary",
  mid + ":child-mid",
  (2 ** 45) + ":proto-45",
]);

const inheritedBackward = [];
Array.prototype.reduceRight.call(child, (_, v, i) => {
  inheritedBackward.push(i + ":" + v);
}, undefined);
assert.compareArray(inheritedBackward, [
  (2 ** 45) + ":proto-45",
  mid + ":child-mid",
  boundary + ":proto-boundary",
]);

// Deleting large-index properties exercises both first-time (old.without)
// and cached (old.deletion) transitions in SpaceDeletePlainNamed.
function makeDeletable() {
  return {
    length: 2 ** 50,
    [boundary]: "b",
    [mid]: "m",
  };
}
const d1 = makeDeletable();
assert.sameValue(Array.prototype.indexOf.call(d1, "m"), mid);
delete d1[mid]; // first-time deletion from shared shape
assert.sameValue(Array.prototype.indexOf.call(d1, "m"), -1);
assert.sameValue(Array.prototype.lastIndexOf.call(d1, "b"), boundary);

const d2 = makeDeletable();
assert.sameValue(Array.prototype.indexOf.call(d2, "m"), mid);
delete d2[mid]; // cached old.deletion hit
assert.sameValue(Array.prototype.indexOf.call(d2, "m"), -1);
assert.sameValue(Array.prototype.lastIndexOf.call(d2, "b"), boundary);

delete proto[boundary];
delete proto[2 ** 45];
const afterProtoDelete = [];
Array.prototype.forEach.call(child, (v, i) => {
  afterProtoDelete.push(i + ":" + v);
});
assert.compareArray(afterProtoDelete, [mid + ":child-mid"]);

// Proxy on the prototype chain at indices > MaxArrayIndex must preserve has/get trap order.
const trapLog = [];
const proxyProto = new Proxy({}, {
  has(target, key) {
    trapLog.push("has:" + String(key));
    return key === String(mid + 1);
  },
  get(target, key, receiver) {
    trapLog.push("get:" + String(key));
    if (key === String(mid + 1)) {
      return "from-proxy";
    }
    return undefined;
  },
});
const withProxy = Object.create(proxyProto);
withProxy.length = mid + 3;
assert.sameValue(Array.prototype.indexOf.call(withProxy, "from-proxy", mid), mid + 1);
assert.compareArray(trapLog, [
  "has:" + mid,
  "has:" + (mid + 1),
  "get:" + (mid + 1),
]);

trapLog.length = 0;
assert.sameValue(Array.prototype.lastIndexOf.call(withProxy, "from-proxy", mid + 2), mid + 1);
assert.compareArray(trapLog, [
  "has:" + (mid + 2),
  "has:" + (mid + 1),
  "get:" + (mid + 1),
]);

// All 5 holeSteps / moveSteps mutating methods (shift, unshift, splice, copyWithin, reverse)
// skip holes above MaxArrayIndex without hanging.
{
  const len = 2 ** 50;

  // shift
  const s = { length: len, 0: "first", [mid]: "mid", [len - 1]: "last" };
  assert.sameValue(Array.prototype.shift.call(s), "first");
  assert.sameValue(s.length, len - 1);
  assert.sameValue(0 in s, false);
  assert.sameValue(mid in s, false);
  assert.sameValue(s[mid - 1], "mid");
  assert.sameValue((len - 1) in s, false);
  assert.sameValue(s[len - 2], "last");

  // unshift
  const u = { length: len, [mid]: "mid" };
  assert.sameValue(Array.prototype.unshift.call(u, "a", "b"), len + 2);
  assert.sameValue(u.length, len + 2);
  assert.sameValue(u[0], "a");
  assert.sameValue(u[1], "b");
  assert.sameValue(mid in u, false);
  assert.sameValue(u[mid + 2], "mid");

  // splice (delete > insert, delete < insert, and pure deletion above MaxArrayIndex)
  const sp1 = { length: len, [mid]: "mid", [len - 1]: "end" };
  const removed1 = Array.prototype.splice.call(sp1, mid, 5, "x");
  assert.sameValue(removed1.length, 5);
  assert.sameValue(removed1[0], "mid");
  assert.sameValue(1 in removed1, false);
  assert.sameValue(sp1.length, len - 4);
  assert.sameValue(sp1[mid], "x");
  assert.sameValue(sp1[len - 5], "end");
  assert.sameValue((len - 1) in sp1, false);

  const sp2 = { length: len, [mid]: "mid" };
  const removed2 = Array.prototype.splice.call(sp2, mid - 1, 1, "a", "b", "c");
  assert.sameValue(removed2.length, 1);
  assert.sameValue(0 in removed2, false);
  assert.sameValue(sp2.length, len + 2);
  assert.sameValue(sp2[mid - 1], "a");
  assert.sameValue(sp2[mid + 1], "c");
  assert.sameValue(sp2[mid + 2], "mid");

  // copyWithin (forward and backward across large hole spans)
  const cw = { length: len, [mid]: "mid", [len - 2]: "near-end" };
  Array.prototype.copyWithin.call(cw, boundary, mid, len);
  assert.sameValue(cw[boundary], "mid");
  assert.sameValue(cw[boundary + (len - 2 - mid)], "near-end");
  Array.prototype.copyWithin.call(cw, mid, boundary, boundary + 10);
  assert.sameValue(cw[mid], "mid");

  // reverse
  const rev = { length: len, 1: "lo", [mid]: "mid", [len - 2]: "hi" };
  Array.prototype.reverse.call(rev);
  assert.sameValue(rev[1], "hi");
  assert.sameValue(rev[len - 2], "lo");
  assert.sameValue(rev[len - 1 - mid], "mid");
  assert.sameValue(mid in rev, false);
}

// Non-plain ordinary built-in objects (Date, Map) also skip holes cleanly.
for (const target of [new Date(0), new Map()]) {
  target.length = 2 ** 50;
  target[mid] = "val";
  assert.sameValue(Array.prototype.indexOf.call(target, "val"), mid);
  Array.prototype.reverse.call(target);
  assert.sameValue(target[2 ** 50 - 1 - mid], "val");
  assert.sameValue(mid in target, false);
}

// Exotic-index prototypes (String object, TypedArray) must still be observed.
{
  const strProto = new String("xyz");
  const fromStr = Object.create(strProto);
  Object.defineProperty(fromStr, "length", { value: 5 });
  assert.sameValue(Array.prototype.indexOf.call(fromStr, "y"), 1);
  assert.sameValue(Array.prototype.lastIndexOf.call(fromStr, "z"), 2);

  const taProto = new Uint8Array([10, 20, 30]);
  const fromTA = Object.create(taProto);
  Object.defineProperty(fromTA, "length", { value: 5 });
  assert.sameValue(Array.prototype.indexOf.call(fromTA, 20), 1);
  assert.sameValue(Array.prototype.lastIndexOf.call(fromTA, 30), 2);
}

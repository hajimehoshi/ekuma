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

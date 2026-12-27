/*---
description: Sparse prototypes and deleted sparse indices preserve array-method semantics across forward and backward scans
---*/

// Sparse prototype with holes and non-index properties.
const proto = [];
proto[100000] = "p100k";
proto[500000] = "p500k";
proto.extra = "ignored";

const a = Object.create(proto);
a.length = 600000;
a[250000] = "a250k";

const forward = [];
Array.prototype.forEach.call(a, (v, i) => {
  forward.push(i + ":" + v);
});
assert.compareArray(forward, ["100000:p100k", "250000:a250k", "500000:p500k"]);

const backward = [];
Array.prototype.reduceRight.call(a, (_, v, i) => {
  backward.push(i + ":" + v);
}, undefined);
assert.compareArray(backward, ["500000:p500k", "250000:a250k", "100000:p100k"]);

// Alternating between two sparse arrays and a sparse prototype.
const b = Object.create(proto);
b.length = 600000;
b[300000] = "b300k";

const seenA = [];
const seenB = [];
for (let r = 0; r < 4; r++) {
  seenA.length = 0;
  seenB.length = 0;
  Array.prototype.forEach.call(a, (v, i) => seenA.push(i + ":" + v));
  Array.prototype.forEach.call(b, (v, i) => seenB.push(i + ":" + v));
}
assert.compareArray(seenA, ["100000:p100k", "250000:a250k", "500000:p500k"]);
assert.compareArray(seenB, ["100000:p100k", "300000:b300k", "500000:p500k"]);

// Deleting all sparse indices from the prototype and receiver.
delete proto[100000];
delete proto[500000];
delete a[250000];

const afterDelete = [];
Array.prototype.forEach.call(a, (v, i) => afterDelete.push(i + ":" + v));
assert.compareArray(afterDelete, []);

const afterDeleteBack = [];
Array.prototype.reduceRight.call(a, (_, v, i) => afterDeleteBack.push(i + ":" + v), undefined);
assert.compareArray(afterDeleteBack, []);

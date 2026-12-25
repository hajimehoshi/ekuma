// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.prototype.toSorted sorts undefined and holes last as undefined, reads the elements before the first comparison, and leaves its receiver unchanged"
---*/

const dense = [3, 1, 2];
const sorted = dense.toSorted((a, b) => a - b);
assert.compareArray(dense, [3, 1, 2]);
assert.compareArray(sorted, [1, 2, 3]);

const withUndef = [undefined, 3, undefined, 1, 2, undefined];
const sortedUndef = withUndef.toSorted((a, b) => a - b);
assert.compareArray(sortedUndef, [1, 2, 3, undefined, undefined, undefined]);
assert.sameValue(3 in sortedUndef, true);
assert.sameValue(5 in sortedUndef, true);

const allUndef = [undefined, undefined];
const sortedAllUndef = allUndef.toSorted();
assert.compareArray(sortedAllUndef, [undefined, undefined]);

assert.sameValue([].toSorted().length, 0);

const mutated = [3, 1, 2];
const sortedMutated = mutated.toSorted((a, b) => {
	mutated[0] = 99;
	return a - b;
});
assert.compareArray(sortedMutated, [1, 2, 3]);
assert.sameValue(mutated[0], 99);

const sparse = [3, , 1];
const sortedSparse = sparse.toSorted((a, b) => a - b);
assert.compareArray(sortedSparse, [1, 3, undefined]);
assert.sameValue(2 in sortedSparse, true);

const arrayLike = { length: 3, 0: 3, 1: undefined, 2: 1 };
const sortedLike = Array.prototype.toSorted.call(arrayLike, (a, b) => a - b);
assert.compareArray(sortedLike, [1, 3, undefined]);

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.prototype.sort writes back the elements that it read before the first comparison, then undefined, and deletes the indices of the holes"
---*/

const sortInts = [];
for (let i = 199; i >= 0; i--) sortInts.push(i);
sortInts.sort((a, b) => a - b);
for (let i = 0; i < 200; i++) {
	assert.sameValue(sortInts[i], i);
}

const sortNums = [];
for (let i = 199; i >= 0; i--) sortNums.push(i + 0.5);
sortNums.sort((a, b) => a - b);
for (let i = 0; i < 200; i++) {
	assert.sameValue(sortNums[i], i + 0.5);
}

// Every evaluation of the literal creates an array in the order of the literal.
for (let i = 0; i < 5; i++) {
	const lit = [3, 1, 2];
	lit.sort((a, b) => a - b);
	assert.sameValue(lit[0], 1);
	assert.sameValue(lit[1], 2);
	assert.sameValue(lit[2], 3);
}

// undefined comes last and does not become a hole.
const sortUndef = [undefined, "b", undefined, "a", "c"];
sortUndef.sort();
assert.compareArray(sortUndef, ["a", "b", "c", undefined, undefined]);
assert.sameValue(3 in sortUndef, true);
assert.sameValue(4 in sortUndef, true);

const sortPush = [3, 1, 2];
let pushed = false;
sortPush.sort((a, b) => {
	if (!pushed) {
		pushed = true;
		sortPush.push(99);
	}
	return a - b;
});
assert.compareArray(sortPush, [1, 2, 3, 99]);

const sortDel = [3, 1, 2];
let deleted = false;
sortDel.sort((a, b) => {
	if (!deleted) {
		deleted = true;
		delete sortDel[1];
	}
	return a - b;
});
assert.compareArray(sortDel, [1, 2, 3]);
assert.sameValue(1 in sortDel, true);

const sortShrink = [3, 1, 2];
let shrunk = false;
sortShrink.sort((a, b) => {
	if (!shrunk) {
		shrunk = true;
		sortShrink.length = 1;
	}
	return a - b;
});
assert.compareArray(sortShrink, [1, 2, 3]);

const sortSparse = [3, , 1, undefined, , 2];
sortSparse.sort((a, b) => a - b);
assert.sameValue(sortSparse.length, 6);
assert.sameValue(sortSparse[0], 1);
assert.sameValue(sortSparse[1], 2);
assert.sameValue(sortSparse[2], 3);
assert.sameValue(sortSparse[3], undefined);
assert.sameValue(3 in sortSparse, true);
assert.sameValue(4 in sortSparse, false);
assert.sameValue(5 in sortSparse, false);

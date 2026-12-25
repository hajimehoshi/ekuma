// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "forEach, map, filter, some and every pass each element, its index, the array and thisArg to the callback, and visit holes only when a prototype has the element"
---*/

const ints = [];
for (let i = 0; i < 200; i++) ints.push(i);
const nums = [];
for (let i = 0; i < 200; i++) nums.push(i + 0.5);
const mixed = [];
for (let i = 0; i < 20; i++) mixed.push(i % 2 === 0 ? "v" + i : i);
const sparse = new Array(6);
sparse[1] = 10;
sparse[4] = 40;

function checkDense(arr, expectSum, matchPred, matchCount, someTarget, everyFailAt) {
	const ctx = { mul: 1 };
	let forEachSum = 0;
	let forEachCount = 0;
	arr.forEach(function (v, i, self) {
		assert.sameValue(self, arr);
		assert.sameValue(this, ctx);
		assert.sameValue(arr[i], v);
		forEachSum += v * this.mul;
		forEachCount++;
	}, ctx);
	assert.sameValue(forEachCount, arr.length);
	assert.sameValue(forEachSum, expectSum);

	const mapped = arr.map(function (v, i, self) {
		assert.sameValue(self, arr);
		assert.sameValue(this, ctx);
		return v + i;
	}, ctx);
	assert.sameValue(mapped.length, arr.length);
	assert.sameValue(mapped[0], arr[0]);
	assert.sameValue(mapped[arr.length - 1], arr[arr.length - 1] + (arr.length - 1));

	const filtered = arr.filter(function (v, i, self) {
		assert.sameValue(self, arr);
		assert.sameValue(this, ctx);
		return matchPred(v, i);
	}, ctx);
	assert.sameValue(filtered.length, matchCount);

	let someCalls = 0;
	const found = arr.some(function (v, i, self) {
		assert.sameValue(self, arr);
		assert.sameValue(this, ctx);
		someCalls++;
		return v === someTarget;
	}, ctx);
	assert.sameValue(found, true);
	assert.sameValue(someCalls, arr.indexOf(someTarget) + 1);
	assert.sameValue(arr.some(() => false), false);

	let everyCalls = 0;
	const allMatch = arr.every(function (v, i, self) {
		assert.sameValue(self, arr);
		assert.sameValue(this, ctx);
		everyCalls++;
		return i < everyFailAt;
	}, ctx);
	assert.sameValue(allMatch, false);
	assert.sameValue(everyCalls, everyFailAt + 1);
	assert.sameValue(arr.every(() => true), true);
}

checkDense(ints, 19900, (v) => v % 2 === 0, 100, 137, 50);
checkDense(nums, 20000, (v) => v >= 100, 100, 137.5, 40);

{
	const seen = [];
	mixed.forEach((v, i) => seen.push(i + ":" + v));
	assert.sameValue(seen.length, 20);
	assert.sameValue(seen[0], "0:v0");
	assert.sameValue(seen[1], "1:1");
	assert.sameValue(seen[19], "19:19");
	const mapped = mixed.map((v, i) => typeof v === "string" ? v.toUpperCase() : v * 2);
	assert.sameValue(mapped[0], "V0");
	assert.sameValue(mapped[1], 2);
	assert.sameValue(mapped[18], "V18");
	assert.sameValue(mapped[19], 38);
	const numsOnly = mixed.filter((v) => typeof v === "number");
	assert.sameValue(numsOnly.length, 10);
	assert.sameValue(numsOnly[0], 1);
	assert.sameValue(numsOnly[9], 19);
	assert.sameValue(mixed.some((v) => v === "v14"), true);
	assert.sameValue(mixed.some((v) => v === "missing"), false);
	assert.sameValue(mixed.every((v) => v !== null), true);
	assert.sameValue(mixed.every((v) => typeof v === "string"), false);
}

// Only indices 1 and 4 are visited.
{
	const visited = [];
	sparse.forEach((v, i) => visited.push(i + "=" + v));
	assert.compareArray(visited, ["1=10", "4=40"]);
	const mapped = sparse.map((v) => v + 1);
	assert.sameValue(mapped.length, 6);
	assert.sameValue(0 in mapped, false);
	assert.sameValue(mapped[1], 11);
	assert.sameValue(2 in mapped, false);
	assert.sameValue(mapped[4], 41);
	assert.sameValue(5 in mapped, false);
	const filtered = sparse.filter((v) => v > 0);
	assert.compareArray(filtered, [10, 40]);
	assert.sameValue(sparse.some((v, i) => i === 4 && v === 40), true);
	assert.sameValue(sparse.some((v) => v === undefined), false);
	assert.sameValue(sparse.every((v) => typeof v === "number"), true);
}

// The holes at 2 and 5 are visited with the elements of Array.prototype.
Array.prototype[2] = 200;
Object.defineProperty(Array.prototype, 5, {
	configurable: true,
	get() { return 500; },
});
try {
	const visited = [];
	sparse.forEach((v, i) => visited.push(i + "=" + v));
	assert.compareArray(visited, ["1=10", "2=200", "4=40", "5=500"]);
	const mapped = sparse.map((v) => v * 2);
	assert.sameValue(mapped.length, 6);
	assert.sameValue(0 in mapped, false);
	assert.sameValue(mapped[1], 20);
	assert.sameValue(mapped[2], 400);
	assert.sameValue(3 in mapped, false);
	assert.sameValue(mapped[4], 80);
	assert.sameValue(mapped[5], 1000);
	const filtered = sparse.filter((v) => v >= 100);
	assert.compareArray(filtered, [200, 500]);
	assert.sameValue(sparse.some((v) => v === 200), true);
	assert.sameValue(sparse.every((v) => v < 500), false);
} finally {
	delete Array.prototype[2];
	delete Array.prototype[5];
}

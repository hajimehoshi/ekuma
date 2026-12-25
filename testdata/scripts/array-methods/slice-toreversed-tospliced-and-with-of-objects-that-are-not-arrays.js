// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "slice, toReversed, toSpliced and with accept arguments objects, typed arrays, array-like objects and proxies. Only slice keeps holes"
---*/

function sliceArgs() {
	return Array.prototype.slice.call(arguments, 1, -1);
}
const slicedArgsSmall = sliceArgs(10, 20, 30, 40, 50);
assert.sameValue(Array.isArray(slicedArgsSmall), true);
assert.sameValue(slicedArgsSmall.length, 3);
assert.sameValue(slicedArgsSmall[0], 20);
assert.sameValue(slicedArgsSmall[2], 40);
const slicedArgsEmpty = sliceArgs(10);
assert.sameValue(Array.isArray(slicedArgsEmpty), true);
assert.sameValue(slicedArgsEmpty.length, 0);

const taSmall = new Int32Array([10, 20, 30, 40]);
const slicedTaSmall = Array.prototype.slice.call(taSmall, 1, 3);
assert.sameValue(Array.isArray(slicedTaSmall), true);
assert.compareArray(slicedTaSmall, [20, 30]);

const taLarge = new Int32Array(200);
for (let i = 0; i < 200; i++) taLarge[i] = i;
const slicedTaLarge = Array.prototype.slice.call(taLarge);
assert.sameValue(Array.isArray(slicedTaLarge), true);
assert.sameValue(slicedTaLarge.length, 200);
assert.sameValue(slicedTaLarge[0], 0);
assert.sameValue(slicedTaLarge[199], 199);

const sparseLikeSmall = { length: 6, 0: "a", 1: "b", 4: "e" };
const slicedSparseSmall = Array.prototype.slice.call(sparseLikeSmall);
assert.sameValue(slicedSparseSmall.length, 6);
assert.sameValue(slicedSparseSmall[0], "a");
assert.sameValue(slicedSparseSmall[1], "b");
assert.sameValue(2 in slicedSparseSmall, false);
assert.sameValue(3 in slicedSparseSmall, false);
assert.sameValue(slicedSparseSmall[4], "e");
assert.sameValue(5 in slicedSparseSmall, false);

const sparseLikeLarge = { length: 100, 0: 1, 1: 2, 50: 51, 99: 100 };
const slicedSparseLarge = Array.prototype.slice.call(sparseLikeLarge);
assert.sameValue(slicedSparseLarge.length, 100);
assert.sameValue(slicedSparseLarge[0], 1);
assert.sameValue(slicedSparseLarge[1], 2);
assert.sameValue(2 in slicedSparseLarge, false);
assert.sameValue(49 in slicedSparseLarge, false);
assert.sameValue(slicedSparseLarge[50], 51);
assert.sameValue(slicedSparseLarge[99], 100);

const sparseLikeHoleAt0 = { length: 50, 25: "mid" };
const slicedHoleAt0 = Array.prototype.slice.call(sparseLikeHoleAt0);
assert.sameValue(slicedHoleAt0.length, 50);
assert.sameValue(0 in slicedHoleAt0, false);
assert.sameValue(slicedHoleAt0[25], "mid");
assert.sameValue(49 in slicedHoleAt0, false);

const proxyLog = [];
const proxyTarget = [10, 20, 30];
const proxySlice = Array.prototype.slice.call(new Proxy(proxyTarget, {
	has(t, p) { proxyLog.push("has:" + String(p)); return p in t; },
	get(t, p, r) { proxyLog.push("get:" + String(p)); return Reflect.get(t, p, r); },
}), 0, 2);
assert.compareArray(proxySlice, [10, 20]);
assert.sameValue(proxyLog.includes("has:0"), true);

const toRevTaSmall = Array.prototype.toReversed.call(taSmall);
assert.compareArray(toRevTaSmall, [40, 30, 20, 10]);
const toRevTaLarge = Array.prototype.toReversed.call(taLarge);
assert.sameValue(toRevTaLarge.length, 200);
assert.sameValue(toRevTaLarge[0], 199);
assert.sameValue(toRevTaLarge[199], 0);
const toRevSparse = Array.prototype.toReversed.call({ length: 4, 0: "a", 3: "d" });
assert.sameValue(toRevSparse.length, 4);
assert.sameValue(toRevSparse[0], "d");
assert.sameValue(1 in toRevSparse, true);
assert.sameValue(toRevSparse[1], undefined);
assert.sameValue(toRevSparse[3], "a");

const toSplTaSmall = Array.prototype.toSpliced.call(taSmall, 1, 2, 99, 98, 97);
assert.compareArray(toSplTaSmall, [10, 99, 98, 97, 40]);
const toSplTaLarge = Array.prototype.toSpliced.call(taLarge, 100, 2, 999, 998);
assert.sameValue(toSplTaLarge.length, 200);
assert.sameValue(toSplTaLarge[99], 99);
assert.sameValue(toSplTaLarge[100], 999);
assert.sameValue(toSplTaLarge[101], 998);
assert.sameValue(toSplTaLarge[102], 102);

const withTaSmall = Array.prototype.with.call(taSmall, 2, 77);
assert.compareArray(withTaSmall, [10, 20, 77, 40]);
const withTaLarge = Array.prototype.with.call(taLarge, 100, 777);
assert.sameValue(withTaLarge.length, 200);
assert.sameValue(withTaLarge[100], 777);
assert.sameValue(withTaLarge[99], 99);

const tooLong = { length: 4294967296 };
assert.throws(RangeError, () => Array.prototype.toReversed.call(tooLong));
assert.throws(RangeError, () => Array.prototype.with.call(tooLong, 0, 1));
assert.throws(RangeError, () => Array.prototype.slice.call(tooLong));

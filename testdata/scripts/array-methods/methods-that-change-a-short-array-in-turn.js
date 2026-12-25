// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "splice, reverse, push, unshift, shift, copyWithin and fill change a short array in turn, and join, slice, toReversed, toSpliced, concat and the searches read it"
---*/

assert.compareArray((function() {
	const a = [1, 2, 3, 4, 5];
	const j1 = a.join("-");
	const j2 = ["a", "b", "c"].join(":");
	const j3 = [1, , 3].join(",");
	const sl = a.slice(1, 4);
	const sp = a.splice(1, 2, 20, 30, 40);
	a.reverse();
	const tr = a.toReversed();
	const ts = a.toSpliced(1, 2, 99);
	return [j1, j2, j3, sl, sp, a, tr, ts];
})().flat(Infinity), [
	"1-2-3-4-5", "a:b:c", "1,,3",
	2, 3, 4,
	2, 3,
	5, 4, 40, 30, 20, 1,
	1, 20, 30, 40, 4, 5,
	5, 99, 30, 20, 1,
]);

assert.compareArray((function() {
	const a = [10, 20, 30];
	const p = a.push(40, 50);
	const u = a.unshift(1, 2);
	const sh = a.shift();
	a.copyWithin(1, 3, 5);
	a.fill(7, 2, 4);
	const idx = a.indexOf(7);
	const lidx = a.lastIndexOf(7);
	const inc = a.includes(40);
	const cat = a.concat([100, 200]);
	const fr = Array.from(cat);
	return [p, u, sh, a, idx, lidx, inc, cat, fr];
})().flat(Infinity), [
	5, 7, 1,
	2, 30, 7, 7, 40, 50,
	2, 3, true,
	2, 30, 7, 7, 40, 50, 100, 200,
	2, 30, 7, 7, 40, 50, 100, 200,
]);

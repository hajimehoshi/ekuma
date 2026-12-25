// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "compound additions of lengths, elements, products, shifts and globals, and loops that count in each direction"
---*/

const results = (function() {
	globalThis.fusionNumber = 7;
	function args(i, start) {
		let s = start;
		s += arguments.length;
		s += arguments[0];
		s += arguments[i];
		return s;
	}
	function update(a, i, s) {
		s += a.length;
		s += i * 3;
		s += i & 7;
		s += i >> 1;
		s += i << 1;
		s += a[i + i];
		let p = i * s; s += p;
		for (const v of a) s += v;
		s += fusionNumber;
		a[i] -= s; a[i] -= 2; a[0] -= s; a[0] -= 2; --a[1];
		a[i] = s & 7;
		s += a[i++] >> 1;
		s += a[i++] & 7;
		return [a, i, s];
	}
	let k = 0;
	function loops(s) {
		for (let i = 0; i < 5; i += 2) s += i;
		for (let i = 6; i > 0; i -= 2) s += i;
		for (let i = 4; i > 0; --i) s += i;
		let j = 0;
		do { s += j; } while (j++ < 4);
		do { s += j; } while (j-- > 0);
		while (j < 3) { j++; ++k; }
		while (j > 0) { j--; --k; }
		s += j + k;
		return s;
	}
	return [args(1, 4), args(0, "s"), update([1,2,3], 0, 2), update([1,"2",3], 1, "s"), loops(1)];
})();

assert.compareArray(results.flat(Infinity), [
	11, "s200",
	3, 1, 3, 2, 21,
	NaN, 0, 3, 3, "s331023NaN123703",
	55,
]);
delete globalThis.fusionNumber;

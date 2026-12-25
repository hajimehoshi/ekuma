// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "closures that count, generators, tail calls, comparisons with literals and finally blocks"
---*/

const results = (function() {
	"use strict";
	function makeCounter(start) {
		let n = start;
		return {
			inc(d) { n += d; return n; },
			get() { return n; },
		};
	}
	function* gen(limit) {
		for (let i = 0; i < limit; i++) {
			yield i * 2;
		}
		return limit;
	}
	function tailSum(n, acc) {
		if (n === 0) return acc;
		return tailSum(n - 1, acc + n);
	}
	function jumps(v) {
		const a = v ?? "nullish";
		const b = v === undefined ? "undef" : "def";
		const c = v === null ? "null" : (v === true ? "true" : (v === false ? "false" : "other"));
		const d = v === 3 ? "three" : (v !== 2.5 ? "not2.5" : "2.5");
		return [a, b, c, d];
	}
	function withFinally(throwIt) {
		const log = [];
		try {
			log.push("try");
			if (throwIt) throw new RangeError("boom");
			return ["ok", log];
		} catch (e) {
			log.push(e.name);
			return ["caught", log];
		} finally {
			log.push("finally");
		}
	}
	const c = makeCounter(5);
	const g = gen(3);
	const gOut = [];
	for (let step = g.next(); !step.done; step = g.next()) {
		gOut.push(step.value);
	}
	return [
		c.inc(3), c.inc(4), c.get(),
		gOut,
		tailSum(20, 0),
		jumps(undefined), jumps(null), jumps(true), jumps(false), jumps(3), jumps(2.5), jumps(0),
		withFinally(false), withFinally(true),
	];
})();

assert.compareArray(results.flat(Infinity), [
	8, 12, 12,
	0, 2, 4,
	210,
	"nullish", "undef", "other", "not2.5",
	"nullish", "def", "null", "not2.5",
	true, "def", "true", "not2.5",
	false, "def", "false", "not2.5",
	3, "def", "other", "three",
	2.5, "def", "other", "2.5",
	0, "def", "other", "not2.5",
	"ok", "try", "finally",
	"caught", "try", "RangeError", "finally",
]);

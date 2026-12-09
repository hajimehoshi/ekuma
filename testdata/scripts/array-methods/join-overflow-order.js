// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.prototype.join and toLocaleString throw RangeError at the overflow point without reading past it"
---*/

// Dense array with 1 MiB separator: throws RangeError at the overflow index
// (1024 on 64-bit, 128 on 32-bit) and does not read elements past that point.
{
	const sep = "x".repeat(1 << 20);
	let reads = 0;
	let sentinelCalled = false;
	const a = new Array(1100);
	for (let i = 0; i < 1099; i++) {
		a[i] = {
			toString() {
				reads++;
				return "";
			},
		};
	}
	a[1099] = {
		toString() {
			sentinelCalled = true;
			throw new EvalError("should not be reached");
		},
	};
	let caught = null;
	try {
		a.join(sep);
	} catch (e) {
		caught = e;
	}
	assert.sameValue(caught instanceof RangeError, true, "dense join throws RangeError");
	assert.sameValue(sentinelCalled, false, "sentinel element after overflow is not read");
	assert.sameValue(reads === 1024 || reads === 128, true, "reads stopped at exact overflow boundary: " + reads);
}

// Sparse array with a throwing element past the separator overflow point.
{
	const log = [];
	const a = [];
	a.length = 4294967295;
	a[4000000000] = {
		toString() {
			log.push("ts");
			throw new EvalError("mine");
		},
	};
	let caught = null;
	try {
		a.join("ab");
	} catch (e) {
		caught = e;
	}
	assert.sameValue(caught instanceof RangeError, true, "sparse join throws RangeError");
	assert.sameValue(log.length, 0, "toString past overflow is not called");
}

// Array.prototype.toLocaleString on a huge sparse array throws RangeError without buffering.
{
	const a = [];
	a.length = 2 ** 31;
	let caught = null;
	try {
		a.toLocaleString();
	} catch (e) {
		caught = e;
	}
	assert.sameValue(caught instanceof RangeError, true, "toLocaleString huge length throws RangeError");
}

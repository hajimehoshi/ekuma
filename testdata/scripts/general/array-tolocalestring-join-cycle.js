// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Array.prototype.toLocaleString and Array.prototype.join share a single per-agent cycle guard"
---*/

{
	// Element's toLocaleString returns an array containing the outer array;
	// ToString of that returned array invokes join(), which must elide the outer array.
	const arr = [
		{
			toLocaleString() {
				return [1, arr];
			},
		},
	];
	assert.sameValue(arr.toLocaleString(), "1,");
	assert.sameValue(arr.toLocaleString(), "1,");
}

{
	// Symmetric case: join -> element toString -> toLocaleString on the outer array.
	const arr = [
		{
			toString() {
				return "x:" + arr.toLocaleString();
			},
		},
	];
	assert.sameValue(arr.join(), "x:");
	assert.sameValue(arr.join(), "x:");
}

{
	// Cross-realm toLocaleString -> join cycle elision.
	const r1 = $262.createRealm();
	const r2 = $262.createRealm();
	const arr = [
		{
			toLocaleString() {
				return [1, arr];
			},
		},
	];
	Object.setPrototypeOf(arr, r2.global.Array.prototype);
	assert.sameValue(r1.global.Array.prototype.toLocaleString.call(arr), "1,");
}

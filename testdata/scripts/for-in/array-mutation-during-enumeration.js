// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "plain array mutations during for-in enumeration"
flags: [noStrict]
---*/

{
	function run(array, method, args) {
		var called = false;
		var keys = [];
		for (var key in array) {
			keys.push(key);
			if (!called) {
				called = true;
				Reflect.apply(method, array, args);
			}
		}
		return keys;
	}
	assert.compareArray(run([1, , 3], Array.prototype.unshift, [0]), ["0"]);
	assert.compareArray(run([1, , 3], Array.prototype.splice, [0, 0, 0]), ["0"]);
}

{
	var a = [10, 20, 30];
	var keys = [];
	try {
		for (var k in a) {
			keys.push(k);
			if (k === "0") {
				delete a[1];
			} else if (k === "2") {
				Object.prototype[1] = "proto";
			}
		}
	} finally {
		delete Object.prototype[1];
	}
	assert.compareArray(keys, ["0", "2", "1"]);
}

{
	var a = [10, 20, 30];
	var keys = [];
	try {
		for (var k in a) {
			keys.push(k);
			if (k === "0") {
				a.length = 0;
				Object.prototype[0] = "proto0";
				Object.prototype[1] = "proto1";
			}
		}
	} finally {
		delete Object.prototype[0];
		delete Object.prototype[1];
	}
	assert.compareArray(keys, ["0", "1"]);
}

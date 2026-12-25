// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "JSON.stringify of an array of primitives, objects with toJSON, wrappers, BigInts, holes and raw JSON, with a replacer function and a replacer array"
---*/

const primitives = [
	0, -0, 42, -123.5, NaN, Infinity, -Infinity,
	"", "short", "a\"b\\c\n\t", "a longer string without escapes", "longer\0\x1f\b\f\r\"\\escape", "\u{1F600}\uD800",
	true, false, null, undefined, Symbol("sym"),
];
assert.sameValue(JSON.stringify(primitives), "[0,0,42,-123.5,null,null,null," +
	'"","short","a\\"b\\\\c\\n\\t","a longer string without escapes","longer\\u0000\\u001f\\b\\f\\r\\"\\\\escape","\u{1F600}\\ud800",' +
	"true,false,null,null,null]");

const integers = Array.from({ length: 64 }, (_, i) => i - 32);
assert.sameValue(JSON.stringify(integers), "[" + integers.join(",") + "]");
const fractions = Array.from({ length: 40 }, (_, i) => i + 0.5);
fractions[0] = -0;
fractions[1] = NaN;
fractions[2] = Infinity;
fractions[3] = -Infinity;
assert.sameValue(JSON.stringify(fractions), "[0,null,null,null," + fractions.slice(4).join(",") + "]");

// toJSON gets the index as a string.
let keys = [];
function withToJSON(result) {
	return {
		toJSON(key) {
			keys.push(key);
			return result;
		},
	};
}
const boxedNumber = Object(7);
boxedNumber.valueOf = () => 7;
const objects = [1, withToJSON("ok"), withToJSON(undefined), boxedNumber, Object(true), function() {}, JSON.rawJSON("99")];
assert.sameValue(JSON.stringify(objects), '[1,"ok",null,7,true,null,99]');
assert.compareArray(keys, ["1", "2"]);

const large = 123456789012345678901234567890n;
assert.throws(TypeError, () => JSON.stringify([1, 42n]));
assert.throws(TypeError, () => JSON.stringify([1, large]));
keys = [];
BigInt.prototype.toJSON = function(key) {
	keys.push(key);
	return this.toString();
};
try {
	assert.sameValue(JSON.stringify([1, 42n, large]), '[1,"42","123456789012345678901234567890"]');
	assert.compareArray(keys, ["1", "2"]);
} finally {
	delete BigInt.prototype.toJSON;
}

// A hole is null, or the element that the prototype has.
const holes = [10, , , "end"];
assert.sameValue(JSON.stringify(holes), '[10,null,null,"end"]');
Array.prototype[1] = "proto";
try {
	assert.sameValue(JSON.stringify(holes), '[10,"proto",null,"end"]');
} finally {
	delete Array.prototype[1];
}

const mixed = [1, "two", true, null, undefined];
keys = [];
assert.sameValue(JSON.stringify(mixed, (key, value) => {
	if (key !== "") keys.push(key);
	if (typeof value === "number") return value * 10;
	return typeof value === "boolean" ? undefined : value;
}), '[10,"two",null,null,null]');
assert.compareArray(keys, ["0", "1", "2", "3", "4"]);
// A replacer array selects the keys of objects only.
assert.sameValue(JSON.stringify(mixed, ["0"], 2), '[\n  1,\n  "two",\n  true,\n  null,\n  null\n]');

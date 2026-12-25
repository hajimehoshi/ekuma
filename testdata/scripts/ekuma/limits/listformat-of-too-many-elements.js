// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "format and formatToParts of Intl.ListFormat throw a RangeError for more than 2 ** 19 elements, and close the iterator"
---*/

const limit = 1 << 19;
const list = new Intl.ListFormat("ja", { type: "unit", style: "narrow" });
const long = new Array(limit + 1).fill("");
assert.throws(RangeError, () => list.format(long));
assert.throws(RangeError, () => list.formatToParts(long));

let closed;
function iterable(last) {
	let i = 0;
	return {
		[Symbol.iterator]() {
			return {
				next() {
					i++;
					return i <= limit + 1 ? { value: i <= limit ? "" : last, done: false } : { value: undefined, done: true };
				},
				return() {
					closed = true;
					return { done: true };
				},
			};
		},
	};
}
closed = false;
assert.throws(RangeError, () => list.format(iterable("")));
assert.sameValue(closed, true);
// The element past the limit is checked for its type first.
closed = false;
assert.throws(TypeError, () => list.format(iterable(123)));
assert.sameValue(closed, true);

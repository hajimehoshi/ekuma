// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

/*---
description: "Temporal unknown era is rejected only after reading later fields and checking required fields"
---*/

function eraError(fields) {
	try {
		Temporal.PlainDate.from(fields);
	} catch (e) {
		return e;
	}
}

const invalidEra = "\uD800".repeat((8 << 20) / 3);
const laterError = new TypeError();
assert.sameValue(eraError({
	calendar: "gregory",
	era: invalidEra,
	get eraYear() { throw laterError; },
}), laterError);
assert.sameValue(eraError({
	calendar: "gregory", era: invalidEra, eraYear: 1, month: 1,
}) instanceof TypeError, true);
assert.sameValue(eraError({
	calendar: "gregory", era: invalidEra, eraYear: 1, month: 1, day: 1,
}) instanceof RangeError, true);

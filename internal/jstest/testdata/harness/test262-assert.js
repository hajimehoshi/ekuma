// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

var assert = {
    sameValue(actual, expected, message) {
        if (actual === expected) {
            // Equal zeros have the same sign when their reciprocals match.
            if (actual !== 0 || 1 / actual === 1 / expected) return;
        } else if (actual !== actual && expected !== expected) {
            return;
        }
        const prefix = message === undefined ? "Values differ" : message;
        throw new Test262Error(prefix + ": actual=" + String(actual) + ", expected=" + String(expected));
    },
    throws(expected, fn, message) {
        try {
            fn();
        } catch (error) {
            assert.sameValue(error?.constructor, expected, message);
            return;
        }
        throw new Test262Error(message || "Expected an exception");
    },
    compareArray(actual, expected, message = "Array") {
        assert.sameValue(actual.length, expected.length, message + " length");
        for (let i = 0; i < expected.length; i++) {
            assert.sameValue(actual[i], expected[i], message + "[" + i + "]");
        }
    }
};

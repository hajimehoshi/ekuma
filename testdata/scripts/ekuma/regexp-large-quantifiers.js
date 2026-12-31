// Large RegExp quantifiers must preserve the optional repetition span (hi - lo)
// and avoid 32-bit signed counter overflow after zero-width mandatory fast-forward.

// Bounded optional repetition above math.MaxInt32 (F-01).
assert.compareArray(/(?:|a){2147483647,2147483648}/.exec("aa"), ["a"]);
assert.compareArray(/(?:|a){2147483648,2147483650}/.exec("aaa"), ["aa"]);
assert.compareArray(/(?:|a){2147483648,2147483648}/.exec("a"), [""]);
assert.compareArray(/(?:|a){1000000000000000000000,1000000000000000000002}/.exec("aaa"), ["aa"]);
assert.compareArray(/(?:|a){999999999999999999999,1000000000000000000001}/.exec("aaa"), ["aa"]);
assert.compareArray(/(?:|a){0,2147483648}/.exec("aaa"), ["aaa"]);
assert.compareArray(/(?:|a){2147483647,2147483648}?b/.exec("ab"), ["ab"]);

// Out-of-order bounds above math.MaxInt32 remain syntax errors.
assert.throws(SyntaxError, () => new RegExp("(?:|a){2147483649,2147483648}"));
assert.throws(SyntaxError, () => new RegExp("(?:|a){1000000000000000000001,1000000000000000000000}"));

// Unbounded repetition with large mandatory count must not wrap counter on 32-bit targets (F-02).
assert.compareArray(/(?:|a){2147483647,}/.exec("aa"), ["aa"]);
assert.compareArray(/(?:|(a)){2147483647,}/.exec("aa"), ["aa", "a"]);
assert.compareArray(/(?:|(a)){2147483647,}b/.exec("aab"), ["aab", "a"]);

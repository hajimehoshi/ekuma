# Local JavaScript tests

These regression tests use Test262 front matter and the [local 0BSD harness](../../internal/jstest/testdata/harness/).
Run them with `go test -short ./...` without a Test262 checkout.
`TestFusionDifferentialScripts` in `internal/runtime/engine` also compares results from
selected scripts across four compilation and execution modes.

Group `.js` files by feature into existing feature directories (or a new directory when adding a
cohesive group of tests for a feature). Avoid adding new catch-all files to `general/` and avoid
creating one-file micro-directories when a broader feature directory fits. Use `negative` metadata
for expected uncaught errors. Cross-realm tests can include `realm-assertions.js`.

Check individual results directly with `assert.sameValue`. When the result is an array, a typed
array, or a sequence of events, use `assert.compareArray` to check its length and each element.
Use `assert.throws` for a call that must throw a specific error type.
Keep string conversions and joins only when the test needs their behavior.

Place tests that depend on Ekuma's own implementation choices rather than ECMA-262 or ECMA-402
requirements under `ekuma/`: `ekuma/limits/` for recursion, stack-depth, and size/resource limits,
`ekuma/error-messages/` for implementation-defined error message wording, and `ekuma/stack-traces/`
for `Error.prototype.stack` formatting and frame conventions. Keep specification-mandated tests
(such as proper tail calls and spec-required `RangeError` checks) in feature directories.

Scripts run in both sloppy and strict mode by default. Set `noStrict`, `onlyStrict`, or
`module` in `flags` to select a mode. Async tests add `async` and finish with `$DONE`.

Without `-short`, the runner also compiles scripts with assignment shortcuts disabled and evaluates
each normally compiled script three times in one VM. It compares completion values, assertions,
printed lines, and uncaught stack frames across runs. Objects, functions, and symbols are compared
by type. For repeated evaluation, the runner wraps top-level lexical declarations and their
surrounding statements in a block after any directives. A script that requires a fresh realm sets
`noRepeat` in `flags` and gives a `noRepeatReason`. Module tests run once.

For example, run the local proxy tests or Ekuma implementation tests with:

```sh
go test . -run '^TestScripts$/^proxy$/'
go test . -run '^TestScripts$/^ekuma/'
```

Prefer a test here to a Go test in any package when JavaScript can observe
everything the test checks. Keep tests of Go APIs, host configuration, Go
constants, script completion values, exact source positions, internal state,
garbage collection, and cancellation in Go. Module loader integration tests also
remain in Go.

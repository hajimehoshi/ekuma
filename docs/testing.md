# Testing

```sh
go test ./...
```

Use `go test -short ./...` to run the [local regression tests](../testdata/scripts) and skip
external suites. Add `-tags=ekumavalidate` to check bytecode generation and execution.

Add a regression test to the local regression tests rather than to Go tests when JavaScript can
observe everything it checks, even for a change to an internal package. Tests that depend on
Ekuma-specific limits or `Error.prototype.stack` formatting live under `testdata/scripts/ekuma/`;
their [README](../testdata/scripts/README.md) describes the layout and what stays in Go.

## Conformance tests

`go test .` runs the external suites when their checkouts are available. Set the environment
variables below or place the checkouts at the listed paths under the user cache directory.
The [CI setup](../.github/actions/checkout-suites/action.yml) checks out Test262 in full, lists the V8 paths,
and selects ICU files from the [upstream path inventory](../internal/icutest/upstream-paths.tsv).

| Suite | Environment variable | Default cache path | CI revision | Expectations |
|---|---|---|---|---|
| [ICU 78.3 (Unicode 17.0.0 (UCD) and CLDR 48.2 collation)](https://github.com/unicode-org/icu/tree/release-78.3) | `EKUMA_ICU_78` | `ekuma/icu-78` | [Revision](../internal/icutest/testdata/icu-78-revision.txt) | [Test expectations](../internal/icutest/testdata/icu-expectations.json) |
| [ICU 79.1 (Unicode 18.0.0 (UCD) and CLDR 49 locale and formatting data)](https://github.com/unicode-org/icu/tree/release-79.1) | `EKUMA_ICU_79` | `ekuma/icu-79` | [Revision](../internal/icutest/testdata/icu-79-revision.txt) | [Test expectations](../internal/icutest/testdata/icu-expectations.json) |
| [Test262](https://github.com/tc39/test262) | `EKUMA_TEST262` | `ekuma/test262` | [Revision](../internal/jstest/testdata/test262-revision.txt) | [Test expectations](../internal/jstest/testdata/test262-expectations.json) |
| V8 [Intl](https://github.com/v8/v8/tree/main/test/intl), [mjsunit](https://github.com/v8/v8/tree/main/test/mjsunit), [Mozilla](https://github.com/v8/v8/tree/main/test/mozilla), and [WebKit](https://github.com/v8/v8/tree/main/test/webkit) | `EKUMA_V8` | `ekuma/v8` | [Revision](../internal/jstest/testdata/v8-revision.txt) | [Test expectations](../internal/jstest/testdata/v8-expectations.json) |

A checkout at the default path must be at the CI revision, or its tests stop with the commands that
update it. A checkout that an environment variable selects can be at any revision.

See the [ICU fixture inventory](../internal/icutest/README.md) for coverage and focused test commands.
If the local Go toolchain's `zoneinfo.zip` differs from the pinned tzdata archive used by
`TestICU/transitions`, set `EKUMA_ICU_ZONEINFO` to a local copy of the pinned `zoneinfo.zip`.

When `EKUMA_TEST262` is set (or the Test262 checkout is present in the default cache path),
`go test ./internal/compiler` also runs `TestValidateTest262`, compiling and validating Test262
scripts with `(*bytecode.Func).Validate`.

When a fixture and a published specification or data release disagree, record what the fixture
expects, which revision Ekuma follows, and what change would warrant revisiting the decision.
Put the note beside the expected failure, or beside the local regression test when the fixture passes.

For V8's Mozilla suite, fetch the data revision pinned by V8 from the Ekuma repository root:

```sh
bash internal/jstest/checkout-mozilla.sh "$EKUMA_V8"
```

With both V8 and Test262 checked out, `TestV8Test262` also runs V8's local Test262 cases.

Use `-test262.dir` or `-v8.dir` to select a checkout-relative directory, the corresponding
`filter` flag to match part of a test path, or `-test262.unicode` / `-v8.unicode` to select a
supported Unicode version (for example `17.0.0` or `18.0.0`). On Linux, CI runs the Test262 and
V8 suites under both the default Unicode version (`17.0.0`) and `18.0.0`.

```sh
go test -count=1 -v -run '^TestTest262$' . -test262.dir test/intl402/Collator
go test -count=1 -v -run '^TestV8$' . -v8.dir test/intl/collator
```

To run the opt-in differential tests against a local Node.js (V8/ICU) binary, set
`EKUMA_NODE_DIFF=1` (or `EKUMA_NODE=/path/to/node`). For `Intl` (the curated matrix and randomized
fuzzer), control the fuzzer's seed, case count, and comma-separated API filter with
`-intl.diff.seed`, `-intl.diff.cases`, and `-intl.diff.api`; for module loading, linking, and
evaluation, run `TestModuleModelDiffNode` in `./internal/runtime/engine`:

```sh
EKUMA_NODE_DIFF=1 go test -count=1 -v -run '^TestIntlDiff' ./intl -intl.diff.seed=1 -intl.diff.cases=500
EKUMA_NODE_DIFF=1 go test -count=1 -v -run '^TestModuleModelDiffNode$' ./internal/runtime/engine
```

## ICU conformance results

Ekuma checks its pure Go implementation of `Intl` (ECMA-402) against ICU’s own tests for
collation, segmentation, and locale-aware formatting. The suite also checks Unicode normalization
and `Temporal` calendars. In 136 of 148 subtests, Ekuma matched the pinned ICU 78.3 and 79.1
fixtures on every case it ran. The other 12 recorded 395 expected differences, including 278
where only the spacing in a formatted date range differed, 62 in `Intl.DisplayNames`
(`localeDisplayName.txt`) where Ekuma preserves parentheses inside dialect display names per
UTS #35 Part 2 where ICU replaces them, and 32 where ECMA-402 derives date ranges from the
resolved single-date pattern rather than ICU’s raw input skeleton. When an upstream fixture
disagrees with ECMA-402 or CLDR, Ekuma follows the specification. The run had no unexpected
failures. See the [ICU coverage inventory](../internal/icutest/upstream-inventory.md).

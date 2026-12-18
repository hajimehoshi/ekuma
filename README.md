# Ekuma

[![Go Reference](https://pkg.go.dev/badge/github.com/hajimehoshi/ekuma.svg)](https://pkg.go.dev/github.com/hajimehoshi/ekuma)

Ekuma is a JavaScript engine written in pure Go. Its bytecode interpreter runs without a JIT. It
implements nearly all of ES2026. The Go API is unstable. See [Status](#status).

<!--
Maintainers: When Ekuma v1 is released, remove the sentence
"The Go API is unstable." and this comment.
-->

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/hajimehoshi/ekuma"
)

func main() {
	ctx := context.Background()
	var vm ekuma.VM
	script, err := vm.ParseScript(ctx, "hello.js", `"Hello, " + ["wor", "ld"].join("")`)
	if err != nil {
		log.Fatalf("parse: %v", err)
	}
	result, err := script.Evaluate(ctx)
	if err != nil {
		log.Fatalf("evaluate: %v", err)
	}
	fmt.Println(result.String()) // Hello, world
}
```

The zero value of `ekuma.VM` is ready to use. A `VM` must not be copied after first use.

## Performance

<!-- BEGIN jsbench charts -->

![Benchmark time relative to Ekuma in the V8 benchmark suite v7](_bench/results/darwin_arm64/v8-benchmark-suite-time.svg?v=F7DYS3GV3O)

![Benchmark time relative to Ekuma in the QuickJS microbench](_bench/results/darwin_arm64/quickjs-microbench-time.svg?v=3UQV54RHII)

<!-- END jsbench charts -->

Each value is the geometric mean of the benchmark times relative to Ekuma in one round of
the suite. Lower is faster.

<!-- BEGIN jsbench summary -->

```
                          V8 benchmark    QuickJS
                          suite v7        microbench      Version
Ekuma                      1.00            1.00           v0.6.0-alpha.0.20261218130000-11d6c4507170
goja                      12.0            11.5            v0.0.0-20261203221755-2444fb574d84
Sobek                     12.1            11.9            v0.0.0-20261125131616-0e687e3d4abf
moejs                      1.51            2.33           v0.1.1
Paserati                   7.59            9.43  (72/74)  v0.10.1
otto                      65.6    (9/10)    n/a           v0.5.1
go-quickjs (interpreter)   1.21            1.18           v0.46.0
go-quickjs (JIT)           0.448           0.663          v0.46.0
modernc.org/quickjs        5.59            5.02           v0.28.0
BeastJS                    1.48            1.35           v0.36.0
QJS                       12.7    (6/10)  12.0   (69/74)  v0.0.6
QuickJS (C)                2.67            2.10           v0.0.0-20260604125329-3d5e064e9dd6
go-spidermonkey            6.71            7.18           v0.5.0
v8go (interpreter)         1.27            1.34           v0.45.0
v8go (JIT)                 0.0628          0.266          v0.45.0
```

Measured on 2026-12-18: Apple M3 Pro, macOS 27.2, go1.27.4.

<!-- END jsbench summary -->

`(k/n)` means that the engine and Ekuma both completed k of n benchmarks. The mean covers
those paired results. See the [benchmark method](_bench/README.md#method),
[individual results](_bench/RESULTS.md), and [Ekuma CPU profile](_bench/TUNING.md#cpu-profiling).

## Differences from other engines for Go

<!--
Maintainers: When updating engine versions in _bench/go.mod, check the Latest
release column below and update release versions and dates as needed. The
Performance section records the engine versions used for its measurements.
-->

| Engine | Latest release | Implementation | Execution strategy | Pure Go | Host platforms | ECMAScript | Modules | `Intl` | `Temporal` |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Ekuma | v0.5.2 (2026-12-12) | Written in Go | Bytecode interpreter | ✅ | Go targets | ES2026 | ✅ | ✅ | ✅ |
| [goja](https://github.com/dop251/goja) | None | Written in Go | Bytecode interpreter | ✅ | Go targets | ES5.1, and much of ES2015 and later | ❌ | ❌ | ❌ |
| [Sobek](https://github.com/grafana/sobek) | None | Written in Go | Bytecode interpreter | ✅ | Go targets | ES5.1, and much of ES2015 and later | ⚠️ Experimental | ❌ | ❌ |
| [moejs](https://github.com/MoeForge/moejs) | v0.1.1 (2026-11-15) | Written in Go | Bytecode interpreter | ✅ | Go targets | Much of modern ECMAScript | ✅ | ⚠️ Partial | ❌ |
| [Paserati](https://github.com/nooga/paserati) | v0.10.1 (2026-10-23) | TypeScript runtime written in Go | Bytecode interpreter | ✅ | Go targets | Much of modern ECMAScript | ✅ | ⚠️ Partial | ⚠️ ISO calendar only |
| [otto](https://github.com/robertkrimen/otto) | v0.5.1 (2024-11-05) | Written in Go | AST interpreter | ✅ | Go targets | ES5 | ❌ | ❌ | ❌ |
| [go-quickjs](https://github.com/go-quickjs/go-quickjs) | v0.46.0 (2026-11-30) | Written in Go with generated assembly | Bytecode interpreter with an optional JIT | ✅ | Go targets without JIT<br>JIT on `linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64` | Most of ES2026 | ✅ | ✅ | ✅ |
| [modernc.org/jit/js](https://pkg.go.dev/modernc.org/jit/js) | v0.5.0 (2026-11-22) | QuickJS, translated from C to Go | Bytecode interpreter with a JIT | ✅ | `linux/amd64` | ES2023 | ✅ | ⚠️ `DateTimeFormat` and `NumberFormat` in en-US | ❌ |
| [modernc.org/quickjs](https://pkg.go.dev/modernc.org/quickjs) | v0.28.0 (2026-12-07) | QuickJS, translated from C to Go | Bytecode interpreter | ✅ | macOS, FreeBSD, Windows (`amd64`, `arm64`)<br>Linux (`386`, `amd64`, `arm`, `arm64`, `loong64`, `ppc64le`, `riscv64`, `s390x`) | ES2023 | ✅ | ⚠️ `DateTimeFormat` and `NumberFormat` in en-US | ❌ |
| [BeastJS](https://github.com/liustack/beastjs) | v0.36.0 (2026-12-05) | QuickJS, compiled to Go assembly | Bytecode interpreter | ✅ | Linux, macOS, Windows (`amd64`, `arm64`) | ES2023 | ✅ | ✅ | ✅ |
| [QJS](https://github.com/fastschema/qjs) | v0.0.6 (2025-10-28) | QuickJS-ng, compiled to WebAssembly and run by wazero | Bytecode interpreter, with wazero AOT where available | ✅ | [wazero targets](https://github.com/wazero/wazero/blob/v1.9.0/README.md#platform) | ES2023 | ✅ | ❌ | ❌ |
| [go-spidermonkey](https://github.com/goccy/go-spidermonkey) | v0.5.0 (2026-07-27) | SpiderMonkey, compiled to WebAssembly and translated to Go | Bytecode interpreter (SpiderMonkey’s Portable Baseline Interpreter) | ✅ | Go targets | Much of modern ECMAScript | ✅ | ⚠️ Partial locale coverage | ✅ |
| [v8go](https://github.com/tommie/v8go) | v0.45.0 (2026-12-05) | Bindings to V8 | JIT compiler, or bytecode interpreter with `--jitless` | ❌ | Android, Linux, macOS (`amd64`, `arm64`)<br>Windows (`amd64`) | ES2025 | ❌ | ✅ | ❌ |

“Go targets” indicates that the core engine has no explicit OS or architecture allowlist.
Ekuma's [CI](.github/workflows/test.yml) runs tests on Linux, macOS, and Windows (including
`386` on Linux and Windows), in Chrome (`js/wasm`), and on WASI (`wasip1/wasm`, selected tests).
It also vets `linux/arm64`, `ios/arm64`, and `android/arm64` and cross-builds for `ios/arm64`.

Ekuma uses a register-based interpreter, hidden classes, inline property caches, and dense
array storage. JavaScript calls reuse interpreter stack space, including proper tail calls.
On 64-bit platforms, an internal VM value occupies two words (16 bytes) and can hold a number,
a signed 64-bit BigInt, or a short string inline. The exported `ekuma.Value` adds a pointer to
the owning realm (`*Realm`), for a total of three words (24 bytes).
Strings use [WTF-8](https://simonsapin.github.io/wtf-8/) to preserve UTF-16 semantics.
`Value.String` can return well-formed strings without copying.
See [ARCHITECTURE.md](ARCHITECTURE.md) for an overview of the package layering, runtime
representations, interpreter tiers, and static invariant tests.

## Host API

The API follows [`syscall/js`](https://pkg.go.dev/syscall/js) for working with values and
functions. JavaScript exceptions return to Go as errors. Parsing, script evaluation, function
calls, property operations, and module operations that can run jobs take a `context.Context` for
cancellation. If a context stops a call, an internal operation fails with `*ekuma.InternalError`,
or a host callback panics or calls `runtime.Goexit`, discard the VM. Further calls on it panic.
The [package documentation](https://pkg.go.dev/github.com/hajimehoshi/ekuma) describes which
values and errors you can still inspect.

### Scripts

A parsed `Script` can be evaluated repeatedly. A second evaluation in the same realm throws
a `SyntaxError` if the script declares a top-level `let`, `const`, or `class`. To share one parse
across VMs, use `ParseUnboundScript` and bind the result in each VM with `VM.BindScript`.

### Modules

Use `VM.ParseModule` or `VM.ParseJSONModule` to parse a module. For host-provided values, use
`VM.NewSyntheticModule` with a map from export names to values or
`VM.NewDefaultExportSyntheticModule` with a single default export.
The host supplies a synchronous loader through `VM.SetModuleLoader`, including for `import()`.
`Module.Evaluate` loads, links, and evaluates the module and returns a promise.
It returns `ekuma.ErrRunning` if the VM is already running JavaScript.
To share one JavaScript module parse across VMs, use `ParseUnboundModule` and bind the result
in each VM with `VM.BindModule`.

### Realms

`VM.NewRealm` creates a global object with its own built-ins. Realms in a VM share values,
jobs, and settings. Use separate VMs for independent JavaScript environments.
Passing a string, symbol, object, or function held in an `ekuma.Value`, or a `*ekuma.Module`,
to another VM panics. The owning VM remains usable. If the panic unwinds through a host
callback, the VM running the callback becomes unusable.

### Promises and jobs

`VM.NewPromise` returns a promise and a resolver for completing it from Go. Pending promise
jobs run before the outermost Go call that executes JavaScript returns. `VM.SetUnhandledRejection`
receives rejections still unhandled after those jobs run. Promise continuations, including
`await`, preserve the host value set by `VM.WithContinuationData` when they were registered.

### Time and randomness

`Date`, `Temporal`, and `Intl.DateTimeFormat` use the local time zone by default. Built-in IANA
zone and link tables track a pinned tzdata release, while transition rules come from the host OS
or Go's `zoneinfo` source. Override the time zone with `VM.SetTimeZone`, the clock with
`VM.SetClock`, and the source of `Math.random` with `VM.SetRandomSource`.
Calling back into the VM or its realms, values, scripts, modules, or promise resolvers from
either the clock or the random source panics and makes the VM unusable.

### Intl

Import the optional `intl` package to enable `Intl`, locale-aware string and formatting
methods, and additional `Temporal` calendars in every VM.

```go
import _ "github.com/hajimehoshi/ekuma/intl"
```

With Go 1.27.4 and default build flags, the import increases the hello-world binary
from 12.3 to 21.1 MiB on macOS arm64 and from 15.9 to 25.1 MiB on `js/wasm`.
`VM.SetLocale` overrides the host default locale.
See the [intl package documentation](https://pkg.go.dev/github.com/hajimehoshi/ekuma/intl)
for host locale selection and [License](#license) for distribution notices.

### Agents

Ekuma starts no goroutines of its own. VMs on different goroutines can share the memory
of a `SharedArrayBuffer`.
`Value.SharedDataBlock` returns the memory, which `VM.ValueOf` turns into a new
`SharedArrayBuffer` of another VM.

`Atomics.wait` throws unless `VM.SetCanBlock` lets the VM block. When another VM notifies
a waiter of `Atomics.waitAsync`, its promise is settled by the
jobs that the waiting VM runs at the end of its current or next outermost call from Go.
`VM.AwaitJobs` runs pending jobs. If none are ready, it waits for an asynchronous waiter to be
notified or time out. With no pending jobs or waiters, it returns immediately.
Like `Module.Evaluate`, it returns `ekuma.ErrRunning` if the VM is already running JavaScript.

## Execution limits

Use a context with a deadline to cancel script execution and the promise jobs it runs.
Property operations such as `Value.Get` and `Value.Set` can run JavaScript through getters,
setters, or proxies, and module operations such as `Module.LoadRequestedModules`, `Module.Link`,
and `Module.Namespace` can also run pending jobs. Parsing operations (`VM.ParseScript`,
`VM.ParseModule`, `VM.ParseJSONModule`, `ParseUnboundScript`, and `ParseUnboundModule`) run no
pending jobs, but still accept a context so large inputs can be bounded with a deadline. Give these
operations a deadline when working with values or inputs from unreliable scripts. Host callbacks
(`Func`, `VM.SetUnhandledRejection`, `VM.SetModuleLoader`, and `VM.SetImportMeta`) receive the
active context, and reentrant calls made inside them also inherit the outer call's context.

Each VM runs in the host process. For untrusted scripts, run Ekuma in a separate process
with operating-system resource limits. See [Missing](#missing) for the current gaps in
per-VM resource controls.

## Status

53,782 of the 53,795 tests of [test262](https://github.com/tc39/test262) pass (99.98%). The other
13 fail for known reasons, which [`test262-failures.txt`](internal/jstest/testdata/test262-failures.txt) lists.

Ekuma checks its pure Go implementation of `Intl` (ECMA-402) against ICU’s own tests for
collation, segmentation, and locale-aware formatting. The suite also checks Unicode normalization
and `Temporal` calendars. In 120 of 131 subtests, Ekuma matched the pinned ICU 78.3 and 79.1
fixtures on every case it ran. The other 11 recorded 394 expected differences, including 278
where only the spacing in a formatted date range differed, 62 in `Intl.DisplayNames`
(`localeDisplayName.txt`) where Ekuma preserves parentheses inside dialect display names per
UTS #35 Part 2 where ICU replaces them, and 32 where ECMA-402 derives date ranges from the
resolved single-date pattern rather than ICU’s raw input skeleton. When an upstream fixture
disagrees with ECMA-402 or CLDR, Ekuma follows the specification. The run had no unexpected
failures. See the [ICU coverage inventory](internal/icutest/upstream-inventory.md).

### Implemented

- Nearly all of the syntax and standard library up to ES2026 and Annex B, with `RegExp` on its own
  backtracking engine
- Features that reached Stage 4 after ES2026: `Temporal`, explicit resource management,
  `Atomics.pause`, `Iterator.zip` and `Iterator.zipKeyed`, and the `chunks`, `windows`,
  `includes` and `join` methods of `Iterator.prototype`
- These proposals, which have not reached Stage 4 and are not yet standard, are always enabled:
  - `import defer`
  - `import source`, `import.source()` and `%AbstractModuleSource%` (Source Phase Imports)
  - `Promise.allKeyed` and `Promise.allSettledKeyed` (Await Dictionary)
  - The `immutable` getter and the `sliceToImmutable` and `transferToImmutable` methods of
    `ArrayBuffer.prototype` (Immutable ArrayBuffer)
  - The `Error.prototype.stack` accessor (Error Stack Accessor)
  - `RegExp.$1` to `RegExp.$9`, and the `input`, `lastMatch`, `lastParen`, `leftContext` and
    `rightContext` properties of `RegExp` with their `$` aliases (Legacy RegExp features)
  - `ShadowRealm`
  - Decorators, auto-accessors (`accessor`) and decorator metadata (`Symbol.metadata`)
  - Private fields, methods and accessors cannot be added to an object that is not extensible
    (Non-extensible Applies to Private)

### Notes on behavior

- `Date`, `Temporal`, and `Intl.DateTimeFormat` use the rules of `time.Local` or the location
  passed to `VM.SetTimeZone` when it has an IANA identifier. Otherwise, `Date` truncates offsets
  to whole minutes and `Temporal` and `Intl` use the current offset as the default time zone.
- Ekuma's generated Unicode tables (including JavaScript identifier tables and `internal/unorm`)
  pin Unicode 17.0.0, while some `RegExp` character property and case helpers and `Intl` character
  classification checks use Go's standard library `unicode` package (which also targets Unicode
  17.0.0 in Go 1.27).
- Built-in IANA time zone and link tables track a pinned tzdata release, while transition rules
  come from the host OS or Go's `time.LoadLocation` (`zoneinfo`) source. With `GOOS=js`, the host's
  `Intl.DateTimeFormat` must also recognize the zone, and local `Date` operations use the
  JavaScript host's `Date` by default.
- Without [Intl](#intl), `Temporal` supports only the `iso8601` calendar, the `toLocale*String`
  methods of `Date` use a fixed English format and those of numbers ignore the locale,
  `localeCompare` compares normalized code units, and case conversion ignores the locale.
- `Intl.Collator` follows CLDR root collation and locale tailorings. In the root, Ekuma sorts
  Han by code point and ICU sorts by radical and stroke.
- `Intl.Segmenter` uses dictionary word boundaries for Chinese, Japanese, Thai, Khmer and
  Burmese text in every locale. Greek locales also tailor sentence breaks at question marks.
- `Intl.DisplayNames` uses a regular CLDR variant's canonical subtag when the display
  locale has no translation. If another subtag has no display name, the result is the
  canonical language code, or `undefined` with `fallback: "none"`. For dialect display names,
  Ekuma preserves parentheses inside the base language or dialect name (`{0}`) per UTS #35 Part 2,
  where ICU's `localeDisplayName.txt` fixture replaces them (62 expected differences).
- `Intl.DurationFormat` separates the fields of the `digital` style as CLDR's duration patterns
  do, such as `1.02.03` in Serbian, where ICU uses the time separator.
- `Intl.DateTimeFormat` uses the names that CLDR's root locale gives a metazone through
  another one, such as `Greenwich Mean Time` for London in winter, where ICU uses the offset.
- `Intl.DateTimeFormat.prototype.formatRange` selects interval patterns from the resolved
  single-date pattern (as ECMA-402 requires and browsers do), whereas ICU's `DateIntervalFormat`
  fixtures test raw input skeletons directly. It also preserves `shortOffset`/`longOffset` time
  zone names, keeps distinct time zone names or offsets across DST fall-back transitions instead
  of collapsing to `"shared"`, and distinguishes flexible `dayPeriod` values within the same
  AM/PM half.
- `Intl.NumberFormat.prototype.formatRange` emits `approximatelySign` for collapsed negative
  `accounting` currency ranges (such as `~($1.00)`), where ICU omits it, and keeps compact affixes
  and bidi-wrapped signs or single-character symbols on both endpoints where ICU collapses them.
- Best-fit locale matching keeps the lookup match of a request whose script is too far from
  every available locale, such as `ha` for `ha-Arab`, where ICU selects the default locale.
- Property inline caches on live functions may retain a small bounded number of the most recently
  observed object shapes and prototypes in the same realm.
- A BigInt has at most 2^30 bits, as in V8: an operation or a conversion whose result would be
  larger throws a RangeError, and a larger literal is a SyntaxError. `VM.ValueOf` panics for a
  larger `*big.Int`, and a `Func` that returns one throws a RangeError.
- During JavaScript execution, Ekuma runs multi-word BigInt division, remainder, and base
  conversion under Go's `crypto/subtle.WithDataIndependentTiming`.
- A `RegExp` match whose backtracking state grows past a fixed limit throws a RangeError; a
  pattern that repeats a group or an alternation over a subject of several hundred thousand
  characters can reach it.
- Source phase imports and `%AbstractModuleSource%` exist, but importing the source of any
  module throws a SyntaxError, since no host API gives a module a module source.
- `Function.prototype[Symbol.metadata]` is `null`, as the spec text of the decorator metadata
  proposal defines it, so a class without decorators inherits `null` unless its superclass has
  metadata.
- `Error.prototype.stack` is an accessor, as the Error Stack Accessor proposal defines it. Its
  setter accepts and stores any value, matching V8, SpiderMonkey, and JavaScriptCore rather than
  throwing a TypeError for non-strings as in the Stage 3 proposal.
- The `caller` and `arguments` properties of sloppy functions, a legacy extension that the
  specification leaves to implementations, are accessors of each function. Browsers instead
  change the accessors of `Function.prototype`, which the specification defines to throw. As in
  SpiderMonkey, `caller` is `null` for a call from a strict function, a generator, an async
  function or a built-in function; a strict direct `eval` inside a sloppy function reports that
  enclosing sloppy function instead. A proper tail call from strict code leaves no frame of the
  strict function, so the function that it calls sees the caller of the strict function instead.
- A `WeakMap` or `WeakSet` entry is stored with its key, since Go's garbage collector has no
  ephemerons. A value that refers back to its `WeakMap` therefore keeps the map alive for as long
  as the key is alive.
- When a `Map` or `Set` is compacted, an unfinished iterator keeps the positions of deleted
  entries until its next step so it can resume in insertion order.

### Missing

Host API for these, some of which the engine has and only the tests use:

- Providing a module source object for `import source` and `import.source()`
- Property descriptors, and listing the keys of an object
- Limits on stack depth or memory, and statistics of the memory that a VM uses

## Running the tests

```sh
go test ./...
```

Use `go test -short ./...` to run the [local regression tests](testdata/scripts) and skip
external suites. Add `-tags=ekumavalidate` to check bytecode generation and execution.

Add a regression test to the local regression tests rather than to Go tests when JavaScript can
observe everything it checks, even for a change to an internal package. Their
[README](testdata/scripts/README.md) lists what stays in Go.

### Conformance tests

`go test .` runs the external suites when their checkouts are available. Set the environment
variables below or place the checkouts at the listed paths under the user cache directory.
The [CI setup](.github/actions/checkout-suites/action.yml) checks out Test262 in full, lists the V8 paths,
and selects ICU files from the [upstream path inventory](internal/icutest/upstream-paths.tsv).

| Suite | Environment variable | Default cache path | CI revision | Expectations |
|---|---|---|---|---|
| [ICU 78.3 (Unicode 17, CLDR 48.2 collation)](https://github.com/unicode-org/icu/tree/release-78.3) | `EKUMA_ICU` | `ekuma/icu` | [Revision](internal/icutest/testdata/icu-revision.txt) | [Expected failures](internal/icutest/testdata/icu-failures.txt) |
| [ICU 79.1 (CLDR 49 locale and formatting data)](https://github.com/unicode-org/icu/tree/release-79.1) | `EKUMA_ICU_CLDR` | `ekuma/icu-cldr` | [Revision](internal/icutest/testdata/icu-cldr-revision.txt) | [Expected failures](internal/icutest/testdata/icu-failures.txt) |
| [Test262](https://github.com/tc39/test262) | `EKUMA_TEST262` | `ekuma/test262` | [Revision](internal/jstest/testdata/test262-revision.txt) | [Expected failures](internal/jstest/testdata/test262-failures.txt) |
| V8 [Intl](https://github.com/v8/v8/tree/main/test/intl), [mjsunit](https://github.com/v8/v8/tree/main/test/mjsunit), [Mozilla](https://github.com/v8/v8/tree/main/test/mozilla), and [WebKit](https://github.com/v8/v8/tree/main/test/webkit) | `EKUMA_V8` | `ekuma/v8` | [Revision](internal/jstest/testdata/v8-revision.txt) | [Test expectations](internal/jstest/testdata/v8-failures.txt) |

See the [ICU fixture inventory](internal/icutest/README.md) for coverage and focused test commands.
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

Use `-test262.dir` or `-v8.dir` to select a checkout-relative directory, or the corresponding
`filter` flag to match part of a test path.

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

## License

Ekuma's code is licensed under [0BSD](LICENSE). The data tables Ekuma generates
from Unicode, CLDR, and ICU releases are licensed under the [Unicode License v3](internal/unicode/LICENSE).
The historical [Chinese](internal/intl/calendar/NOTICE-lunarsolar) and [Korean](internal/intl/calendar/NOTICE-dotnet) calendar tables are licensed under the MIT License.
The ICU4C word-break dictionaries embedded by `intl` include BSD-3-Clause notices ([Burmese](internal/unicode/wordbreak/NOTICE-burmese), [Chinese/Japanese](internal/unicode/wordbreak/NOTICE-cj)) as well as IPADIC and ICOT Free Software terms ([Chinese/Japanese](internal/unicode/wordbreak/NOTICE-cj)).
The [purego](internal/intl/locale/NOTICE-purego) dependency used by `intl` on `GOOS=darwin` and on Cgo-enabled `GOOS=ios` and `GOOS=android` builds is licensed under the Apache License 2.0 (with Go-derived headers under a BSD-3-Clause notice).

Every build embeds Unicode character, emoji, and normalization (`internal/unorm`) data under the
Unicode License v3, so all distributions must include the Unicode copyright and permission notice.

- Windows builds must also include the [CLDR time zone mapping notice](internal/datetime/NOTICE),
  even when built without `intl`.
- Builds that import `github.com/hajimehoshi/ekuma/intl` must also include the following notices.
  - [CLDR locale data](internal/unicode/cldr/NOTICE)
  - [CLDR collation data](internal/unicode/collation/NOTICE)
  - [ICU calendar data](internal/intl/calendar/NOTICE)
  - [Historical Chinese calendar data from Lunar-Solar-Calendar-Converter (MIT)](internal/intl/calendar/NOTICE-lunarsolar)
  - [Historical Korean calendar data from .NET (MIT)](internal/intl/calendar/NOTICE-dotnet)
  - [purego](https://github.com/ebitengine/purego) ([Apache License 2.0](internal/intl/locale/NOTICE-purego); linked on `GOOS=darwin`, and on `GOOS=ios` and `GOOS=android` when Cgo is enabled, for system locale detection)
  - ICU4C word break dictionaries
    - [Thai](internal/unicode/wordbreak/NOTICE-thai)
    - [Khmer](internal/unicode/wordbreak/NOTICE-khmer)
    - [Burmese](internal/unicode/wordbreak/NOTICE-burmese)
    - [Chinese/Japanese](internal/unicode/wordbreak/NOTICE-cj)

# Engine comparison

This module compares the speed of Ekuma with other JavaScript engines for Go. It is a module of
its own, so the engines that it compares are not dependencies of Ekuma.

[RESULTS.md](RESULTS.md) has the results of each benchmark, and [TUNING.md](TUNING.md) notes on
profiling Ekuma and checking a change to its interpreter.

## Engines

| Column | Engine |
|---|---|
| Ekuma | This repository |
| goja | [github.com/dop251/goja](https://github.com/dop251/goja), written in Go |
| Sobek | [github.com/grafana/sobek](https://github.com/grafana/sobek), the fork of goja that k6 uses |
| moejs | [github.com/MoeForge/moejs](https://github.com/MoeForge/moejs), written in Go |
| Paserati | [github.com/nooga/paserati](https://github.com/nooga/paserati), a TypeScript runtime written in Go |
| otto | [github.com/robertkrimen/otto](https://github.com/robertkrimen/otto), written in Go |
| goant (interpreter) | [github.com/robomotionio/goant](https://github.com/robomotionio/goant), a bytecode interpreter written in Go |
| goant (JIT) | The same engine with its baseline JIT enabled |
| go-quickjs (interpreter) | [github.com/go-quickjs/go-quickjs](https://github.com/go-quickjs/go-quickjs), a register-based interpreter written in Go with native handlers |
| go-quickjs (JIT) | The same engine with its experimental JIT enabled |
| modernc.org/quickjs | [modernc.org/quickjs](https://pkg.go.dev/modernc.org/quickjs), QuickJS translated from C to Go |
| modernc.org/jit/js (JIT) | [modernc.org/jit/js](https://pkg.go.dev/modernc.org/jit/js), QuickJS translated to Go with a QBE-based JIT |
| BeastJS | [github.com/liustack/beastjs](https://github.com/liustack/beastjs), QuickJS compiled to Go assembly |
| QJS | [github.com/fastschema/qjs](https://github.com/fastschema/qjs), QuickJS-ng compiled to WebAssembly and run by wazero |
| QuickJS (C) | [QuickJS](https://github.com/bellard/quickjs) in C, as a reference |
| go-spidermonkey | [github.com/goccy/go-spidermonkey](https://github.com/goccy/go-spidermonkey), SpiderMonkey compiled to WebAssembly and translated to Go |
| v8go (interpreter) | [github.com/tommie/v8go](https://github.com/tommie/v8go) with V8's `--jitless` flag, which leaves only its bytecode interpreter |
| v8go (JIT) | The same with V8's JIT compilers, as a reference |

- moejs runs with `MutableIntrinsics: true` so DeltaBlue and RayTrace can extend built-ins during
  setup.
- Paserati runs with TypeScript type checking disabled for the JavaScript suites.
- go-quickjs (JIT) compiles hot functions in the background when `GOMAXPROCS` is greater than 1.
  It may fall back to the interpreter for unsupported code or when the host denies executable memory.
- modernc.org/jit/js (JIT) uses its default background compilation settings. Its JIT supports
  Linux (amd64 and arm64) and macOS (arm64) with Go 1.27. On macOS, the JIT falls back to
  the interpreter when the executable uses the hardened runtime.
- QuickJS (C) is the commit that modernc.org/quickjs translates, the release 2026-06-04, built
  with its Makefile (`-O2`). It runs as a `qjs` process that evaluates the scripts that it reads
  from its standard input, so the benchmarks time it as they time the other engines.
- QJS evaluates every script in strict mode, and its options cannot turn that off, so it fails
  the benchmarks that are sloppy code.
- otto implements ES5 and uses Go's `regexp`, so it cannot parse microbench.js or the regular
  expressions of the RegExp benchmark.

New runs use the Go engine versions pinned in [go.mod](go.mod). QuickJS in C uses the
revision translated by modernc.org/quickjs. [Results](#results) lists the versions used for
the published measurements, and [Environment](RESULTS.md#environment) records their run
configuration.

## Suites

- V8 benchmark suite v7: [the benchmarks of V8](https://github.com/v8/v8/tree/4.5.1/benchmarks)
  at the tag 4.5.1. One iteration is one run of a benchmark after its setup. The benchmarks
  check their results.
- QuickJS microbench: the functions of
  [microbench.js](https://github.com/bellard/quickjs/blob/888481da0b69b369333bfcbf52156273954f8c72/tests/microbench.js)
  that its runner runs, other than `sort_bench`, which measures time itself. One iteration is one
  iteration of the loop of a function, which may perform its operation several times.

The repository contains neither: their files are under the licenses that they state, and some
state none. `go run ./cmd/jsbench` downloads them at fixed revisions and checks their SHA-256
sums.

## Method

- Each benchmark runs in its own process for each engine, with a target duration of 1 second
  for the V8 suite and 200 milliseconds for microbench.js. This run used `GOMAXPROCS=4`.
  The harness loads the benchmark programs and creates the VM. Timing starts after the VM
  parses the programs and runs their setup.
  Once per timed batch, the harness formats a short script with the iteration count (`b.N`).
  The engine parses and evaluates that script to run all `b.N` iterations. The same VM is
  reused as `go test` increases `b.N`, so a JIT can warm up.
- A round runs each benchmark once on every engine, in an order that rotates with the round and
  the benchmark. The published results use three rounds of each suite. By default the harness
  runs 5 rounds of the V8 suite and 3 of microbench.js.
- The tables give the median of the time ratios relative to Ekuma (lower is faster). Each ratio
  pairs results from the same round where both engines succeeded. A suite's row in the summary is
  the geometric mean across benchmarks with paired results. `(k/n)` gives their count when fewer
  than all n benchmarks have results. Failed runs remain in the raw results and appear in
  [Missing results](RESULTS.md#missing-results), even when other rounds succeeded.
- Only time is compared. V8, QuickJS in C, QJS, and go-spidermonkey can allocate memory
  outside the Go heap, so Go allocation counts are not comparable.
- The external `fpcap` watchdog sampled each process's resident size and physical footprint
  every 100 ms. It summed the larger of the two for each process in the benchmark group
  and killed the group if the total exceeded 4 GiB.
  The watchdog was validated with a bounded allocation before the run.
- Small timing differences can reflect noise across rounds. The recorded load averages
  are in [Environment](RESULTS.md#environment).

## Results

<!-- BEGIN jsbench summary -->

```
                          V8 benchmark    QuickJS
                          suite v7        microbench      Version
Ekuma                      1.00            1.00           v0.7.0-alpha.0.20261225202046-f87ba06c7d81
goja                       8.65           12.5            v0.0.0-20261224144934-61795315d335
Sobek                     10.7            13.0            v0.0.0-20261214135830-32fe722227d3
moejs                      1.42            2.68           v0.1.1
Paserati                   7.01           10.5   (72/74)  v0.10.1
otto                      50.6    (9/10)    n/a           v0.5.1
goant (interpreter)        7.95           14.7            v0.3.0
goant (JIT)                2.71            6.58           v0.3.0
go-quickjs (interpreter)   1.03            1.06           v0.49.3
go-quickjs (JIT)           0.273           0.514          v0.49.3
modernc.org/quickjs        4.60            6.08           v0.28.0
modernc.org/jit/js (JIT)   1.74            3.23           v0.8.0
BeastJS                    1.34            1.63           v0.36.6
QJS                        8.77   (6/10)  10.2   (69/74)  v0.0.9
QuickJS (C)                2.40            2.41           v0.0.0-20260604125329-3d5e064e9dd6
go-spidermonkey            6.17            8.96           v0.5.0
v8go (interpreter)         1.30            1.59           v0.46.0
v8go (JIT)                 0.0704          0.282          v0.46.0
```

Measured on 2026-12-26: Apple M3 Pro, macOS 27.3.1, go1.27.4.

<!-- END jsbench summary -->

[RESULTS.md](RESULTS.md) has the tables of each benchmark, the missing results and the environment.

## Running

Have at least 4 GiB of available memory for the benchmark build and run.
Allocation-heavy workloads such as Splay can exceed go-spidermonkey's default
256 MiB of WebAssembly linear memory. The comparison gives that engine 1 GiB.

Use a Go version supported by every engine in the suite. The harness uses make to build
QuickJS in C and needs Clang 21 or later for [v8go](https://github.com/tommie/v8go)'s V8 libc++
headers.
BeastJS and goant support Linux, macOS, and Windows on amd64 and arm64.
Run from this directory:

```sh
go run ./cmd/jsbench
```

It fetches the benchmark programs and builds QuickJS in C into `ekuma/bench` in the user cache
directory, or into the directory that `EKUMA_BENCH` names. It writes the output of `go test` to
`results/GOOS_GOARCH`, which [benchstat](https://pkg.go.dev/golang.org/x/perf/cmd/benchstat) can
read, and prints the tables. On an Apple M3 Pro, the published benchmark rounds took about 41 minutes
and the default round counts would take about 51 minutes. Use
`GOMAXPROCS=4 go run ./cmd/jsbench -rounds 3` to repeat the published run.

- `-suite V8` or `-suite Micro` runs one suite, `-bench` runs the benchmarks whose names match a
  regular expression, and `-rounds` sets the number of rounds.
- `-engine` runs the engines whose names match a regular expression. The mode IDs are
  `goant-interpreter`, `goant-jit`, `go-quickjs-interpreter`, `go-quickjs-jit`, `modernc-jit`,
  `v8go-interpreter`, and `v8go-jit`.
  `-engine '^ekuma$' -results DIR` measures Ekuma alone in about 3 minutes, and benchstat compares
  its results files with earlier ones. Times measured hours apart can differ by 20% on a busy
  machine, so the tables come from runs of all the engines.
- `-engine '^(ekuma|beastjs)$' -results results/ekuma-beastjs` compares Ekuma with BeastJS and
  writes those results to a separate directory.
- Selecting `go-quickjs-jit` adds the `quickjs_jit` build tag automatically. The JIT variant
  runs on Linux (amd64 and arm64), macOS (arm64), and Windows (amd64).
- `-report` makes the tables from the results files without running the benchmarks, and
  `-update README.md,RESULTS.md,../README.md` writes them between the markers of these files.
- `-chart DIR` writes an SVG of the time ratios for each suite. With `-update`, the README image
  links include the first 10 Base32 characters of each SVG's SHA-256 digest. To refresh the charts
  and links from the published results, run:

  ```sh
  go run ./cmd/jsbench -report -results results/darwin_arm64 -chart results/darwin_arm64 -update ../README.md
  ```
- `-setup` only fetches the programs and builds QuickJS in C. Then `go test` runs the benchmarks
  directly, with `-nostdinc++`, which v8go needs and `#cgo` directives cannot give:

  ```sh
  CGO_CXXFLAGS="$(go env CGO_CXXFLAGS) -nostdinc++" go test -run '^$' -bench '^BenchmarkV8$/^Richards$/^(ekuma|goja)$'
  ```

  For `go-quickjs-jit`, pass `-tags quickjs_jit` to `go test`. V8's flags apply to a whole
  process, so `v8go-jit` and `v8go-interpreter` need separate runs.

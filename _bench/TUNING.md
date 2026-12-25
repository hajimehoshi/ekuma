# Tuning Ekuma

These notes measure Ekuma alone, to find where it spends its time and to check a change to it.
[README.md](README.md) describes the comparison with the other engines.

## CPU profiling

On 2026-12-26, Ekuma's fast interpreter loop (`(*agent).execFast`) accounted for 37.4% of
CPU samples directly. The interpreter (`(*agent).exec`) accounted for 71.2% including its
callees. The profile covers all ten V8 benchmarks at `f87ba06c7d81` on an Apple M3 Pro
running macOS 27.3.1 and go1.27.4. It includes parsing, setup, benchmark calibration, and
garbage collection. See the
[profile summary](results/darwin_arm64/ekuma-v8-cpu.txt).

For setup requirements, see [Running](README.md#running). To capture another profile, run
the following commands from `_bench`:

```sh
GOMAXPROCS=4 CGO_CXXFLAGS="$(go env CGO_CXXFLAGS) -nostdinc++" go test -tags quickjs_jit -run '^$' \
  -bench '^BenchmarkV8$/./^ekuma$' -benchtime 1s \
  -cpuprofile /tmp/ekuma-v8-cpu.pprof -o /tmp/ekuma-v8-profile.test
go tool pprof -top -nodecount=15 /tmp/ekuma-v8-profile.test /tmp/ekuma-v8-cpu.pprof
```

Run profiling separately from engine comparisons to keep its overhead out of the timings.
The `ekuma-v8-cpu.txt` profile header records `Build tag: quickjs_jit` because it was captured from
a `_bench` build configured with that tag (used only by `go-quickjs` JIT); profiling Ekuma alone
does not require `-tags quickjs_jit`, and `CGO_CXXFLAGS` is only needed when building `_bench`
with Cgo-based comparison engines such as `v8go`.

## Instruction counts and the dispatch loop

A change to the interpreter can speed up one architecture and slow down another. Go's register
allocator stores a value that the dispatch loop carries in the block that dominates all of its
reloads. When a fast path runs out of registers and reloads such a value, the store can move to the
loop head and run before every instruction.

Inspect `(*agent).execFast` from `i := &code[pc]`, where the loop jumps back to, through the
jump table for `switch i.Op`. The jump might be `JMP 0(R10)(DX*8)` on amd64 or `JMP (R27)` on arm64.
Run these commands from the repository root.

```sh
GOOS=linux GOARCH=amd64 go test -c -o /tmp/ekuma-amd64.test ./internal/runtime/engine && \
  go tool objdump -s '/internal/runtime/engine\.\(\*agent\)\.execFast$' /tmp/ekuma-amd64.test
GOOS=linux GOARCH=arm64 go test -c -o /tmp/ekuma-arm64.test ./internal/runtime/engine && \
  go tool objdump -s '/internal/runtime/engine\.\(\*agent\)\.execFast$' /tmp/ekuma-arm64.test
```

On `amd64` and `arm64` hosts, `TestExecFastPathsCallNothing` in
`internal/runtime/engine/fastpath_test.go` builds test binaries for both `linux/amd64` and
`linux/arm64` (only the host target with `-short`). It uses `objdump` and DWARF to check for
unexpected Go `CALL` instructions in `execFast` and allows at most two stack spills at the
dispatch head on `amd64` and none on `arm64`. In the same file, `TestTierDispatchSSOT`
checks the `execFast` and `execQuiet` switches against the generated opcode metadata.

A store moved out of the loop head can still run on fast paths, so measure the instruction
count of the whole workload.

A virtual machine often has no hardware counters. On Linux, cachegrind of
[Valgrind](https://valgrind.org/) counts the instructions that a test binary executes, and the
counts repeat to within 0.1%. With `-test.benchtime Nx`, `go test` runs the benchmark function
with b.N = 1 and then b.N = N, each after its setup, so one iteration is the difference between
the counts with N and with 2, divided by N − 2. From the repository root:

```sh
go test -c -o /tmp/ekuma.test .
for n in 2 202; do
  GOGC=off GOMAXPROCS=1 valgrind --tool=cachegrind --cache-sim=no --cachegrind-out-file=/dev/null \
    /tmp/ekuma.test -test.run '^$' -test.bench 'Workload/plugins=12$' -test.benchtime ${n}x 2>&1 | grep 'I refs'
done
```

A benchmark of the V8 suite can be counted the same way with a small program that evaluates
`base.js`, the file of the benchmark and the script of `v8SelectFormat` in `v8_test.go`, and then
runs `__run(n)`.

Time on a shared virtual machine varies by 10% or more from run to run. Compare builds in rounds
that run each build once, in an order that rotates from round to round, with a second build of
the baseline as a control, and take the median of the per-round ratios over 50 to 80 rounds.

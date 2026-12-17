# Architecture

Ekuma is a pure-Go ECMAScript engine built around a register-based bytecode interpreter without a
JIT. This document describes the package layering, runtime representations, compilation and
execution pipeline, cooperative cancellation and host-boundary model, and static invariant tests.

## Package layering and effect boundaries

The core packages form a strict directed acyclic import graph (`A -> B` means `A` imports `B`):

```text
ekuma (root public API)
  -> internal/builtin
       -> internal/runtime/{engine,quiet,value,collection}, internal/json,
          internal/temporal, internal/unorm, ...
  -> internal/runtime/engine
       -> internal/compiler -> internal/ast, internal/bytecode
       -> internal/parser   -> internal/ast, internal/regexp, internal/srcpos
       -> internal/modulegraph -> internal/bytecode
       -> internal/runtime/quiet -> internal/runtime/internal/heap, internal/runtime/collection,
                                    internal/datetime, internal/regexp
       -> internal/runtime/value -> internal/runtime/internal/heap
       -> internal/runtime/internal/heap -> internal/bytecode, internal/cache, internal/element,
                                            internal/limits, internal/numconv, internal/regexp,
                                            internal/shortstrings, internal/wtf8, internal/xstrings
       -> internal/waiterlist, internal/datetime, internal/xerrors, internal/poll

intl (optional ECMA-402 registration)
  -> internal/builtin, internal/builtin/intl, internal/intl/calendar, internal/temporal
       -> internal/intl/{collate,date,displaynames,duration,list,locale,number,plural,segment}
            -> internal/unicode/{cldr,collation,wordbreak}, internal/unorm, internal/localetag, ...
```

The compilation data-flow pipeline runs in the opposite order from source text to execution:

```text
internal/srcpos + internal/parser -> internal/ast -> internal/compiler -> internal/bytecode -> internal/runtime/engine
```

Supporting packages follow the same layering:

- **Leaf primitives and utilities**: `internal/limits` defines target-dependent memory and recursion
  ceilings (`MaxBufferLength`, `SmallAddressSpace`, `ShouldDetach`); `internal/cache` provides
  generic bounded caches (`TwoGen`, `SizedFIFO`) with `runtime/metrics` GC-epoch awareness;
  `internal/poll` defines cooperative interruption polling (`Poller`, `Pacer`, `Copy`, `Clear`,
  `Ranges`, `SortFunc`); `internal/wtf8` implements WTF-8 strings (`Slice`, `Chunks`,
  `LimitedBuilder`); `internal/shortstrings` packs short strings into a 64-bit word;
  `internal/xstrings` holds string casing and search helpers; `internal/xmath` and
  `internal/numconv` implement ECMAScript math and number parsing/formatting; `internal/element`
  defines TypedArray element descriptors; `internal/srcpos` maps UTF-8 source offsets to 1-based
  lines and either code-point columns (`Position`, used for `SyntaxError` and stack frames) or
  UTF-16 code-unit columns (`SourceLine`); `internal/localetag` parses BCP 47 locale tags;
  `internal/unorm` implements Unicode 17.0.0 normalization; `internal/datetime` provides IANA time
  zone/link tables and host zone lookup; `internal/temporal` implements Temporal calendar and
  date-time math; `internal/regexp` implements the backtracking RegExp engine; `internal/waiterlist`
  tracks `Atomics.wait`/`waitAsync` waiters across VMs; `internal/xerrors` defines internal failure
  errors (`*xerrors.InternalError`).
- **Heap and value boundary (`internal/runtime/internal/heap`, `internal/runtime/value`,
  `internal/runtime/collection`)**: `internal/runtime/internal/heap` (package `heap`) defines
  `Value`, `Object`, `Shape`, inline caches, packed arrays, and string/BigInt representations;
  `internal/runtime/collection` implements `Map` and `Set` backing tables on top of `heap`. Nothing
  in `heap` can execute JavaScript or host code. Go's `internal/` package visibility physically
  prevents packages outside `internal/runtime/` from importing `internal/runtime/internal/heap`;
  upper packages (`ekuma`, `intl`, `internal/builtin`, `internal/json`) import
  `internal/runtime/value`, which re-exports only the safe value, object, descriptor, and typed
  buffer surface, while all low-level heap operations are package functions in `heap`.
- **Non-reentrant operations (`internal/runtime/quiet`)**: Holds realm-bound helpers and fast-path
  built-in kernels (including unified unmodified RegExp match/replace/split and `$`-substitution
  expansion) that allocate or mutate objects without ever calling JavaScript or host callbacks.
  Because `quiet` cannot import `engine`, non-reentrancy is enforced at compile time rather than by
  convention.
- **Virtual machine (`internal/runtime/engine`)**: Implements the agent, realms, call frames,
  abstract operations, module loading/linking/evaluation, promise jobs, and the three-tier
  interpreter loop. `internal/modulegraph` provides the generic module export-resolution graph used
  by `engine`.
- **Standard library (`internal/builtin`, `internal/json`)**: `internal/builtin` registers the
  ECMAScript built-in objects and methods on top of `internal/runtime/engine`,
  `internal/runtime/quiet`, and `internal/runtime/value`; `internal/json` implements `JSON.parse`
  and `JSON.stringify`.
- **Optional `Intl` and Unicode data (`intl`, `internal/intl/*`, `internal/builtin/intl`,
  `internal/unicode/*`)**: `intl` registers ECMA-402 and locale-aware hooks at init time.
  `internal/unicode/cldr`, `internal/unicode/collation`, and `internal/unicode/wordbreak` hold
  embedded CLDR and ICU data tables (with `internal/unicode/cldrgen` and `internal/unicode/datafile`
  used by offline generators). Importing `ekuma` without `intl` keeps CLDR and ICU data tables out
  of the binary, using the non-`intl` fallbacks in `internal/builtin`, `internal/temporal`, and
  `internal/runtime/engine` (`internal/nointl` is a test-only package verifying non-`intl` behavior).

## Value, object, and string representation

### Values (`value.Value` / `heap.Value` vs exported `ekuma.Value`)

Internally, on 64-bit targets, `heap.Value` (aliased as `value.Value`) is a two-word (16-byte)
struct containing a `float64` payload `n` and an `*Object` pointer `o`, plus a zero-sized
uncomparable marker field so values cannot be compared with Go's `==` operator:

- `undefined` has `o == nil` (the zero value of `Value`).
- Numbers store the IEEE-754 value in `n` with `o` pointing to a shared `numberObject` sentinel.
- Signed 64-bit BigInts store their two's-complement bits in `n` with `o` pointing to
  `bigInt64Object`; larger BigInts allocate a dedicated `*Object`, giving every BigInt a unique
  representation.
- `null`, `false`, `true`, and internal array holes each use a dedicated singleton `*Object`.
- Short strings of up to `shortstrings.MaxBytes` bytes pack their WTF-8 bytes inline into `n`, with
  `o` pointing to immutable, realm-free `shortStringSentinels` (per-length placeholders) or an
  interned string `*Object`.
- All other strings, symbols, objects, arrays, and functions store their heap `*Object` in `o`.

At the public Go API boundary, exported `ekuma.Value` is a 24-byte struct pairing an internal
`value.Value` with its owning `*Realm`, allowing single-pass cross-VM ownership validation and
zero-copy `GoString` extraction.

### Objects, shapes, and arrays (`heap.Object`)

`heap.Object` is a 32-byte header on 64-bit platforms holding kind, class, flags, pinned/array
mode bits, length/slot metadata, a `*Shape` pointer, an `*objectTail` pointer, and the named
property slot pointer. Plain objects without indexed elements or exotic state share a read-only
`zeroTail` (or a template's shared tail for constant array literals) and allocate a private
`objectTail` only on mutation.

Named properties are described by hidden classes (`Shape`), which form a transition tree mapping
interned property keys to slot offsets and attributes. Property keys carry monotonic `uint64`
`keyID`s and shapes carry monotonic `uint64` `Shape.id`s so transition tables key directly on
`transitionKey{keyID, flags}` without `weak.Make` indirection. Property reads, writes, and global
lookups use per-instruction inline caches keyed on `*Shape` (and prototype invalidation via
`objIsProto`).

Dense arrays and plain objects with array-index elements store element backing via explicit
`elemsData unsafe.Pointer`, `elemsLen`, and `elemsCap` fields on `objectTail` across three element
storage modes: packed `int32` (`packedInts`), packed `float64` (`packedNums`), and general
`[]Value` slots, falling back to sparse storage (`objSparse`) when indices exceed dense bounds or
acquire non-default attributes. Cache and scratch retention across the engine, parser, and compiler
uses `runtime/metrics` (`/gc/cycles/total:gc-cycles`) GC-epoch tracking and `internal/cache`
(`TwoGen`, `SizedFIFO`) to bound memory across GC cycles.

### Strings

Strings are stored in [WTF-8](https://simonsapin.github.io/wtf-8/), which preserves unpaired UTF-16
surrogates while allowing well-formed strings to cross the Go boundary without transcoding. All JS
strings share a realm-free `sharedStringShape` and store cached UTF-16/ASCII/key metadata in a
dedicated `stringMeta` struct. Substring operations consult `limits.ShouldDetach` to clone small
slices out of oversized parent backing buffers.

Long string concatenation avoids quadratic copying through two forward-only builder modes on
exclusively owned (`objExclusive`) string registers:

- **Exclusive append builders (`heap.StringBuf`)**: Grow a shared byte slice in place while only
  one register holds the string; sharing a prefix marks `sharedLen` so earlier views remain
  immutable.
- **Exclusive deque builders (`heap.DequeBuf`, `NewPrependBuf`)**: Handle repeated prepends
  (`s = prefix + s`) and mixed prepend/append sequences in amortized O(1) without reversed-byte
  buffers or repeated full-buffer shifts.

## Frontend and bytecode pipeline

Source text flows through `srcpos` / `parser` -> `ast` -> `compiler` -> `bytecode` ->
`runtime/engine`:

1. `internal/parser` lexes and parses scripts, modules, eval code, and function bodies into the
   `internal/ast` tree, tracking offsets via `internal/srcpos`, pooling scratch buffers via
   `sync.Pool`, and polling `poll.Poller` on large inputs.
2. `internal/compiler` runs an explicit, linear, scratch-pooled pre-codegen scope and binding
   resolution pass (`resolve.go`) assigning dense `BindingID`s and tracking assignment, capture,
   dynamic-scope (`with`/direct `eval`), redeclaration, and module-level flags across ECMAScript
   scoping rules. Bytecode emission uses this metadata for upvalue capture, loop upvalue hoisting
   (including module top-level `const` bindings while preserving TDZ checks), exclusive string/BigInt
   ownership, and targeted constant folding. Post-codegen instruction insertions and dead-op pruning
   share a unified PC-remapping and handler-cover utility (`remap.go`).
3. Opcode definitions and metadata are generated via `//go:generate` from a single declarative
   source of truth in `internal/bytecode/internal/opgen/{spec.go,gen.go}` into
   `internal/bytecode/opcodesgen.go` (verified by `TestGeneratedOpcodesUpToDate`). All `execFast`
   opcodes are ordered contiguously in `[0, NumFastOpcodes)` to keep the dispatch jump table dense.
4. Each 16-byte `bytecode.Instr` starts with `Op` and `Flags`, both backed by `uint16`, followed by
   three `int32` operands `A`, `B`, and `C`. Strict-mode variants share opcodes via `FlagStrict`.
   Instructions needing more than three operands are followed immediately by an `OpExtra` word.
5. The `Flags` bits `FlagFuseNext`, `FlagFuseCompound`, and `FlagUnrollIncGetIndex` mark pairs,
   triples, and unrolled sequences that the interpreter can execute without intermediate dispatch.
6. Before finishing a function, the compiler computes `bytecode.ClearFrom`, runs
   `bytecode.TrimClear` to clear only registers that may be read before definition, and runs
   `AnalyzeShortcuts` for leaf/constructor fast paths.
7. Building or testing with `-tags=ekumavalidate` enables static bytecode validation
   (`(*bytecode.Func).Validate`), poisons uncleared frame registers (`[NumParams, ClearFrom)` and
   `[NumClear, NumRegs)`) with `heap.UninitPoison`, and enables runtime execution checks
   (`validateExec`) across instructions, operands, caches, and string invariants.

## Three-tier interpreter execution

`internal/runtime/engine` manages call frames and stack storage in `frame.go` (splitting inline
`hasStack` from `ensureStack`) and runs bytecode across three tiers in `execfast.go`,
`quietexec.go`, `interp.go`, and `interpslow.go`:

1. **Fast tier (`execFast` in `execfast.go`)**: A call-free hot loop wrapped in an outer frame loop
   that keeps `fp`, `code`, and `regs` loop-invariant across normal opcode dispatches and reloads
   them only on `OpCall` and `OpReturn` (keeping per-instruction dispatch-head stack spills at
   `<= 2` on `amd64` and `0` on `arm64`). When an instruction needs a helper call, allocation, or
   slow path, `execFast` returns the exact unexecuted `pc` to `exec`.
2. **Quiet tier (`execQuiet` in `quietexec.go`)**: Handles instructions and built-in method kernels
   that may allocate or invoke Go helpers in `internal/runtime/quiet` and
   `internal/runtime/internal/heap`, but are guaranteed never to reenter JavaScript or host
   callbacks. `execQuiet` returns `(pc, tierAction)` (`tierRunSlow` or `tierEnterFast`) through a
   single loop-level `enterQuiet` transition in `interp.go` so retry bailouts go directly to `exec`
   and unhandled `InExecFast` opcodes hand off straight to `execFast` (enforced by
   `TestTierDispatchSSOT`).
3. **General tier** (`exec` in `interp.go` and helpers in `interpslow.go`) handles calls, returns,
   closures, exception unwinding, dynamic scopes, generators, async functions, proper tail calls,
   and slow-path abstract operations.

Four-way differential tests in `internal/runtime/engine/fusiondiff_test.go` execute scripts across
`Default`, `Quiet`, `SlowUnfused`, and `SlowUnoptimized` (`CompileScriptUnoptimized`), comparing
values, thrown error messages, and normalized `line:column` stack traces.

### Module loading, linking, and evaluation

Source text, JSON, and synthetic modules are tracked through `internal/modulegraph` and
`internal/runtime/engine/{module,moduleeval,moduleimport}.go`. Synchronous reentrant
`(*Module).Evaluate` while the VM is running JS is forbidden (`ErrRunning`), allowing
`moduleeval.go` to use a single-stack Tarjan DFS for cyclic module graphs, top-level `await`, and
deferred module namespaces (`import defer`).

## Cooperative cancellation, host boundary, and VM lifecycle

Ekuma spawns **zero production goroutines** (`TestNoGoroutine` in `internal/archtest`).
`Atomics.notify` waiter delivery is unified synchronously under `blk.Lock()` via a per-agent
`mailbox`.

Long-running operations across parsing, compilation, execution, regular expressions, string and
collection manipulation, sorting, and `Intl` formatting accept a `poll.Poller`. Loops check
`poller.Poll()` directly or via `poll.Pacer` (every `poll.Interval` steps) and bulk memory helpers
(`poll.Copy`, `poll.Clear`, `poll.Ranges`, `poll.SortFunc`) poll every chunk.

The default function or method name is always the polled version (taking `poll.Poller` as its first
parameter in lower-level packages such as `internal/wtf8`, or using the realm/context poller in
`internal/runtime/internal/heap` and `internal/runtime/engine`). Do not add `*Poll` or `*Polled`
variants of operations. When a context-free exported Go API (or lazy built-in initialization
reachable from one) requires a statically poll-free path (enforced by `TestContextFreeAPINoPoll`),
name the dedicated helper with an `Unpolled` suffix (such as `wtf8.CloneUnpolled` or
`RealmPart.InternUnpolled`) and restrict its use to those context-free paths.

Under Ekuma's trusted Go host model, `boundary.go` validates foreign-VM `Value` and `*Module`
arguments in a single pass and panics fail-fast without poisoning the foreign VM. Reentrant
`SetClock`, `SetRandomSource`, and `(*Module).Evaluate` while running JS are forbidden. When an
unexpected internal invariant panic occurs (including `*InternalError` from corrupt embedded data
tables), a host callback panics or calls `runtime.Goexit`, or the active `context.Context` is
cancelled during `AwaitJobs`, the unwinding VM permanently **poisons** itself (`errPoisoned`):
subsequent execution calls panic, while context-free inspection of already-obtained values and
errors remains safe and race-free.

## Static boundary and invariant test suite

Architectural invariants are enforced automatically by static AST, `go/types`, cross-target `vet`,
and binary DWARF tests. The 19 files in `internal/archtest/` cover the following checks and helpers:

- `program_test.go` loads cross-target `go/types` programs; `allowlist_test.go` loads and validates
  strictly sorted, duplicate-free `testdata/*.tsv` allowlists; `validate_test.go` and
  `novalidate_test.go` select the matching bytecode validation mode.
- `quietboundary_test.go` and `quietsignature_test.go`: Verify that `internal/runtime/quiet` and
  quiet methods cannot reach code that executes JavaScript or host callbacks, cannot bypass exotic
  property lookup semantics, and only expose allowlisted engine operations on `quiet.Context`.
- `contextboundary_test.go`: Enforces that the active `ExecutionContext` and cancellation context
  only cross host and dispatch boundaries through audited paths.
- `storage_test.go`, `storageclosure_test.go`, `rawstorage_test.go`, and `rawaccess_test.go`:
  Enforce raw-storage ownership against `internal/archtest/testdata/rawusers.txt`, raw write/access
  allowlists, and callable-field restrictions in `heap`/`quiet`. (The upper-package boundary is
  enforced directly by the Go compiler via `internal/runtime/internal/heap` and
  `internal/runtime/value`.)
- `protowalk_test.go`: Audits every read of `Shape.Proto` so prototype walks respect exotic
  objects (proxies, lazy objects, module namespaces, typed arrays).
- `nativetable_test.go`: Verifies that native functions are registered only during package
  initialization.
- `safetyboundary_test.go`, `safetypoll_test.go`, `safetyalloc_test.go`, and `safetyconv_test.go`:
  Enforce zero production goroutines (`TestNoGoroutine`), frame invariants, polling coverage on
  unbounded loops and bulk operations, recursion depth guards, allocation bounds, numeric conversion
  boundaries, string/value ownership, standard-library dependencies (`TestStdlibDepsBoundary`), and
  restrictions on `unsafe` imports and `reflect` (`TestUnsafeBoundary`), with audited allowlists
  externalized to sorted `internal/archtest/testdata/*.tsv` files.
- `intlboundary_test.go`: Enforces `Intl` isolation and audited locale/region access patterns across
  `internal/intl/*` and `internal/builtin/intl`.
- `vet_test.go`: Runs `go vet` across representative non-host OS/architecture targets.

Additional static invariant tests outside `internal/archtest/` include:

- `internal/runtime/engine/fastpath_test.go`: Inspects `execFast` via `objdump` and DWARF on both
  `linux/amd64` and `linux/arm64` to verify zero unexpected Go `CALL` instructions and bounded
  dispatch-head stack spills (`amd64 <= 2`, `arm64 == 0`), forbids `!validateExec` guards in fast
  paths, and verifies `exec` / `execFast` / `execQuiet` opcode routing (`TestTierDispatchSSOT`).
- `internal/bytecode/gen_test.go` and `operands_test.go`: Verify `opcodesgen.go` freshness against
  `internal/bytecode/internal/opgen`, opcode metadata, register operand conventions, jump targets,
  and `FlagStrict` pairing.
- `internal/regexp/asciidiff_test.go`: Differentially fuzzes `(*Matcher).run` vs `runASCII` on
  pure-ASCII subjects under tight `MaxStack` budgets (`FuzzRegExpASCIIDiff`).
- `internal/icutest/inventory_test.go`: Verifies that ICU adapter selectors match
  `internal/icutest/upstream-paths.tsv`.
- `license_test.go`: Verifies `SPDX-License-Identifier` and `SPDX-FileCopyrightText` headers across
  all `.go` files and checks that every `LICENSE*`/`NOTICE*` file in the repository is linked from
  `README.md`'s `## License` section.

### Where to add regression tests

- **JavaScript-observable behavior**: Add a script test under [`testdata/scripts/`](testdata/scripts/README.md)
  whenever JavaScript can observe the behavior under test, even for internal package changes.
- **Host API and internal invariants**: Add Go unit tests (`package <pkg>_test` by default, with
  `export_test.go` bridges when internal access is needed) for Go API contracts,
  cancellation/poisoning behavior, concurrency, and internal compiler/heap invariants.

## Maintainers

### Code generation (`//go:generate`)

Generated bytecode tables (`internal/bytecode/opcodesgen.go`) and lookup tables (Unicode
normalization, case folding, RegExp properties, CLDR/collation/word-break data, calendar tables,
`xmath` pow tables, and IANA/Windows time zone tables) are driven by `//go:generate` directives.
Run `go generate ./...` (or target a specific package) to regenerate them; because
`internal/datetime/zonename_windows.go` is Windows-gated, regenerate the Windows time zone mapping
table with:

```sh
GOOS=windows go generate ./internal/datetime
```

### Build tags

- `ekumavalidate`: Enables static bytecode validation (`(*bytecode.Func).Validate`), uncleared
  register poisoning (`UninitPoison`), and runtime interpreter invariant checks (`validateExec`).
- `quickjs_jit` (in the separate `_bench` module): Enables `go-quickjs`'s experimental JIT backend
  on supported targets (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`).

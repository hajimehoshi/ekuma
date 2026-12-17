# Architecture

Ekuma is a pure-Go ECMAScript engine built around a register-based bytecode interpreter without a
JIT. This document describes the package layering, runtime representations, compilation and
execution pipeline, cooperative cancellation model, and static invariant tests.

## Package layering and effect boundaries

The core packages form a strict directed acyclic import graph (`A -> B` means `A` imports `B`):

```text
ekuma (root public API)
  -> internal/builtin
       -> internal/engine, internal/quiet, internal/storage, internal/json,
          internal/collection, internal/temporal, internal/unorm, ...
  -> internal/engine
       -> internal/compiler -> internal/ast, internal/bytecode
       -> internal/parser   -> internal/ast, internal/regexp, internal/srcpos
       -> internal/modulegraph -> internal/bytecode
       -> internal/quiet    -> internal/storage, internal/collection, internal/datetime, internal/regexp
       -> internal/storage  -> internal/bytecode, internal/element, internal/numconv,
                               internal/regexp, internal/shortstrings, internal/wtf8, internal/xstrings
       -> internal/waiterlist, internal/datetime, internal/xerrors, internal/poll

intl (optional ECMA-402 registration)
  -> internal/builtin, internal/builtin/intl, internal/intl/calendar, internal/temporal
       -> internal/intl/{collate,date,displaynames,duration,list,locale,number,plural,segment}
            -> internal/unicode/{cldr,collation,wordbreak}, internal/unorm, internal/localetag, ...
```

The compilation data-flow pipeline runs in the opposite order from source text to execution:

```text
internal/srcpos + internal/parser -> internal/ast -> internal/compiler -> internal/bytecode -> internal/engine
```

Supporting packages follow the same layering:

- **Leaf primitives and utilities**: `internal/limits` defines target-dependent memory and recursion
  ceilings; `internal/poll` defines cooperative interruption polling;
  `internal/wtf8` implements WTF-8 strings; `internal/shortstrings` packs short strings into a
  64-bit word; `internal/xstrings` holds string casing and search helpers; `internal/xmath` and
  `internal/numconv` implement ECMAScript math and number parsing/formatting; `internal/element`
  defines TypedArray element descriptors; `internal/srcpos` maps UTF-8 source offsets to 1-based
  lines and either code-point columns (`Position`, used for `SyntaxError` and stack frames) or
  UTF-16 code-unit columns (`SourceLine`); `internal/localetag` parses BCP 47 locale tags;
  `internal/unorm` implements Unicode 17.0.0 normalization; `internal/datetime` provides IANA time
  zone/link tables and host zone lookup; `internal/temporal` implements Temporal calendar and
  date-time math; `internal/regexp` implements the backtracking RegExp engine; `internal/waiterlist`
  tracks `Atomics.wait`/`waitAsync` waiters across VMs; `internal/xerrors` defines internal failure
  errors (`*xerrors.InternalError`).
- **Data layer (`internal/storage`, `internal/collection`)**: `internal/storage` defines `Value`,
  `Object`, `Shape`, inline caches, packed arrays, and string/BigInt representations;
  `internal/collection` implements `Map` and `Set` backing tables on top of `storage`. Nothing in
  `storage` can execute JavaScript or host code. To prevent packages above `engine` from reaching
  into low-level object representation, `internal/archtest/testdata/storagemembers.txt` lists the only
  `storage` functions, variables, methods, and fields that `builtin` and higher packages may use.
- **Non-reentrant operations (`internal/quiet`)**: Holds realm-bound helpers and fast-path built-in
  kernels that allocate or mutate objects without ever calling JavaScript or host callbacks. Because
  `quiet` cannot import `engine`, non-reentrancy is enforced at compile time rather than by
  convention.
- **Virtual machine (`internal/engine`)**: Implements the agent, realms, call frames, abstract
  operations, module loading/linking/evaluation, promise jobs, and the three-tier interpreter loop.
  `internal/modulegraph` provides the generic module export-resolution graph used by `engine`.
- **Standard library (`internal/builtin`, `internal/json`)**: `internal/builtin` registers the
  ECMAScript built-in objects and methods on top of `engine`, `quiet`, and the allowlisted `storage`
  surface; `internal/json` implements `JSON.parse` and `JSON.stringify`.
- **Optional `Intl` and Unicode data (`intl`, `internal/intl/*`, `internal/builtin/intl`,
  `internal/unicode/*`)**: `intl` registers ECMA-402 and locale-aware hooks at init time.
  `internal/unicode/cldr`, `internal/unicode/collation`, and `internal/unicode/wordbreak` hold
  embedded CLDR and ICU data tables (with `internal/unicode/cldrgen` and `internal/unicode/datafile`
  used by offline generators). Importing `ekuma` without `intl` keeps CLDR and ICU data tables out
  of the binary, using the non-`intl` fallbacks in `internal/builtin`, `internal/temporal`, and
  `internal/engine` (`internal/nointl` is a test-only package verifying non-`intl` behavior).

## Value, object, and string representation

### Values (`storage.Value`)

On 64-bit targets, `storage.Value` is a two-word (16-byte) struct containing a `float64` payload
`n` and an `*Object` pointer `o`, plus a zero-sized uncomparable marker field so values cannot be
compared with Go's `==` operator:

- `undefined` has `o == nil` (the zero value of `Value`).
- Numbers store the IEEE-754 value in `n` with `o` pointing to a shared `numberObject` sentinel.
- Signed 64-bit BigInts store their two's-complement bits in `n` with `o` pointing to
  `bigInt64Object`; larger BigInts allocate a dedicated `*Object`, giving every BigInt a unique
  representation.
- `null`, `false`, `true`, and internal array holes each use a dedicated singleton `*Object`.
- Short strings of up to `shortstrings.MaxBytes` bytes pack their WTF-8 bytes inline into `n`, with
  `o` pointing to a per-length placeholder or interned string `*Object`.
- All other strings, symbols, objects, arrays, and functions store their heap `*Object` in `o`.

### Objects, shapes, and arrays (`storage.Object`)

`storage.Object` is a 32-byte header on 64-bit platforms holding kind, class, flags, pinned/array
mode bits, length/slot metadata, a `*Shape` pointer, an `*objectTail` pointer, and the named
property slot pointer. Plain objects without indexed elements or exotic state share a read-only
`zeroTail` (or a template's shared tail for constant array literals) and allocate a private
`objectTail` only on mutation.

Named properties are described by hidden classes (`Shape`), which form a transition tree mapping
interned property keys to slot offsets and attributes. Property reads, writes, and global lookups
use per-instruction inline caches keyed on `*Shape` (and prototype invalidation via `objIsProto`).

Dense arrays and plain objects with array-index elements use three element storage modes: packed
`int32` (`packedInts`), packed `float64` (`packedNums`), and general `[]Value` slots, falling back
to sparse storage (`objSparse`) when indices exceed dense bounds or acquire non-default attributes.

### Strings

Strings are stored in [WTF-8](https://simonsapin.github.io/wtf-8/), which preserves unpaired UTF-16
surrogates while allowing well-formed strings to cross the Go boundary without transcoding. Long
string concatenation avoids quadratic copying through three builder modes backed by Ekuma's
`storage.StringBuf` (a shared byte slice with an immutable `sharedLen` prefix) on exclusively owned
(`objExclusive`) string registers:

- **Exclusive append builders**: Grow a backing `StringBuf` in place while only one register holds
  the string; sharing a prefix marks `sharedLen` so earlier views remain immutable.
- **Reversed head builders (`objReversed`)**: Support repeated prepends (`s = prefix + s`) in
  amortized O(1) by appending reversed bytes into a `StringBuf` and un-reversing lazily on read.
- **Deque builders**: Handle mixed prepend and append sequences without repeated full-buffer shifts.

## Frontend and bytecode pipeline

Source text flows through `srcpos` / `parser` -> `ast` -> `compiler` -> `bytecode` -> `engine`:

1. `internal/parser` lexes and parses scripts, modules, eval code, and function bodies into the
   `internal/ast` tree, tracking offsets via `internal/srcpos` and polling `poll.Poller` on large
   inputs.
2. `internal/compiler` performs scope analysis, lexical/var binding resolution, upvalue capture,
   targeted constant folding (such as numeric unary/binary literals and compile-time string
   concatenation), and peephole fusion to emit `bytecode.Func` and `bytecode.Module` records.
3. Each 16-byte `bytecode.Instr` starts with `Op` and `Flags`, both backed by `uint16`, followed by
   three `int32` operands `A`, `B`, and `C`. Strict-mode variants share opcodes via `FlagStrict`.
   Instructions needing more than three operands are followed immediately by an `OpExtra` word.
4. The `Flags` bits `FlagFuseNext`, `FlagFuseCompound`, and `FlagUnrollIncGetIndex` mark pairs,
   triples, and unrolled sequences that the interpreter can execute without intermediate dispatch.
   Examples include property-read chains, index-and-increment loops, and multiply-add operations.
5. Before finishing a function, the compiler runs `bytecode.TrimClear`, a compile-time liveness
   pass that computes the smallest register prefix that must be cleared on frame entry to prevent
   observing stale values from reused register windows.
6. Building or testing with `-tags=ekumavalidate` enables static bytecode validation
   (`(*bytecode.Func).Validate`) and runtime execution checks (`validateExec`) across instructions,
   operands, caches, and string invariants.

## Three-tier interpreter execution

`internal/engine` manages call frames and stack storage in `frame.go` and runs bytecode across three
tiers in `execfast.go`, `quietexec.go`, `interp.go`, and `interpslow.go`.

1. **Fast tier (`execFast` in `execfast.go`)**: A call-free hot loop handling arithmetic,
   comparisons, branches, local register moves, cached property accesses, and packed array accesses.
   Keeping `execFast` free of Go function calls avoids call overhead and keeps hot interpreter state
   in registers where register pressure permits (register pressure can still cause stack spills on
   `amd64`). When an instruction needs a helper call, allocation, or slow path, `execFast` returns
   the current frame state to `exec`.
2. **Quiet tier (`execQuiet` in `quietexec.go`)**: Handles instructions and built-in method kernels
   that may allocate or invoke Go helpers in `internal/quiet` and `internal/storage`, but are
   guaranteed never to reenter JavaScript or host callbacks. Because the call stack and register
   backing slice cannot grow or move during a quiet step, `execQuiet` executes multiple instructions
   in sequence without reloading frame slices on every step.
3. **General tier** (`exec` in `interp.go` and helpers in `interpslow.go`) handles calls, returns,
   closures, exception unwinding, dynamic scopes, generators, async functions, proper tail calls,
   and slow-path abstract operations.

### Module loading, linking, and evaluation

Source text, JSON, and synthetic modules are tracked through `internal/modulegraph` and
`internal/engine/module.go`, `moduleeval.go`, and `moduleimport.go`. Loading invokes the host's
synchronous module loader across static dependencies and dynamic `import()`; linking resolves
exports and binds module environments; evaluation implements cyclic module graphs, top-level
`await`, and deferred module namespaces (`import defer`).

## Cooperative cancellation and VM lifecycle

Long-running operations across parsing, compilation, execution, regular expressions, string and
collection manipulation, sorting, and `Intl` formatting accept a `poll.Poller`. Loops check
`poller.Poll()` directly or via `poll.Pacer` (every `poll.Interval` steps) and bulk memory helpers
(`poll.Copy`, `poll.Clear`, `poll.SortFunc`) poll every chunk.

The default function or method name is always the polled version (taking `poll.Poller` as its first
parameter in lower-level packages such as `internal/wtf8`, or using the realm/context poller in
`internal/storage` and `internal/engine`). Do not add `*Poll` or `*Polled` variants of operations.
When a context-free exported Go API (or lazy built-in initialization reachable from one) requires a
statically poll-free path (enforced by `TestContextFreeAPINoPoll`), name the dedicated helper with
an `Unpolled` suffix (such as `wtf8.CloneUnpolled` or `RealmPart.InternUnpolled`) and restrict its
use to those context-free paths.

When the active `context.Context` is cancelled, an internal data-loading operation fails with
`*InternalError` (such as corrupt embedded compressed CLDR, collation, calendar, or dictionary
tables), or a host callback panics or calls `runtime.Goexit`, the interpreter unwinds to the
outermost host boundary and permanently **poisons** the `VM`. Poisoning prevents further execution
on a VM whose internal frames, caches, or partial mutations may be inconsistent: subsequent
execution calls panic, while context-free inspection of already-obtained values and errors remains
safe and race-free.

## Static boundary and invariant test suite

Architectural invariants are enforced automatically by static AST, `go/types`, cross-target `vet`,
and binary DWARF tests. The 19 files in `internal/archtest/` cover the following checks and helpers.

- `program_test.go` loads the cross-target `go/types` programs. `validate_test.go` and
  `novalidate_test.go` select the matching bytecode validation mode.
- `quietboundary_test.go` and `quietsignature_test.go`: Verify that `internal/quiet` and quiet
  methods cannot reach code that executes JavaScript or host callbacks, cannot bypass exotic
  property lookup semantics, and only expose allowlisted engine operations on `quiet.Context`.
- `contextboundary_test.go`: Enforces that the active `ExecutionContext` and cancellation context
  only cross host and dispatch boundaries through audited paths.
- `storageborder_test.go`, `storage_test.go`, `storageclosure_test.go`, `rawstorage_test.go`, and
  `rawaccess_test.go`: Enforce the `internal/storage` API boundary against
  `internal/archtest/testdata/storagemembers.txt`, raw-storage ownership against
  `internal/archtest/testdata/rawusers.txt`, raw write/access allowlists, and callable-field
  restrictions in `storage`/`quiet`.
- `protowalk_test.go`: Audits every read of `Shape.Proto` so prototype walks respect exotic
  objects (proxies, lazy objects, module namespaces, typed arrays).
- `nativetable_test.go`: Verifies that native functions are registered only during package
  initialization.
- `safetyboundary_test.go`, `safetypoll_test.go`, `safetyalloc_test.go`, and `safetyconv_test.go`:
  Enforce frame invariants, polling coverage on unbounded loops and bulk operations, recursion
  depth guards, allocation bounds, numeric conversion boundaries, string/value ownership,
  standard-library dependencies, and restrictions on unsafe imports and reflection.
- `intlboundary_test.go`: Enforces `Intl` isolation and audited locale/region access patterns across
  `internal/intl/*` and `internal/builtin/intl`.
- `vet_test.go`: Runs `go vet` across representative non-host OS/architecture targets.

Additional static invariant tests outside `internal/archtest/` include:

- `internal/engine/fastpath_test.go`: Inspects `execFast` via `objdump` and DWARF on `amd64` and
  `arm64` to verify the hot loop contains no unexpected Go `CALL` instructions (while register
  pressure can still cause stack spills on `amd64`), and forbids `!validateExec` guards in
  interpreter fast paths.

- `internal/bytecode/operands_test.go`: Checks opcode table metadata, register operand conventions,
  jump targets, and `FlagStrict` pairing.
- `internal/icutest/inventory_test.go`: Verifies that ICU adapter selectors match
  `internal/icutest/upstream-paths.tsv`.
- `license_test.go`: Verifies `SPDX-License-Identifier` and `SPDX-FileCopyrightText` headers across
  all `.go` files and checks that every `LICENSE*`/`NOTICE*` file in the repository is linked from
  `README.md`'s `## License` section.

### Where to add regression tests

- **JavaScript-observable behavior**: Add a script test under [`testdata/scripts/`](testdata/scripts/README.md)
  whenever JavaScript can observe the behavior under test, even for internal package changes.
- **Host API and internal invariants**: Add Go unit tests (`package <pkg>_test` by default, with
  in-package `*_test.go` allowed for white-box representation or scratch checks) for Go API
  contracts, cancellation/poisoning behavior, concurrency, and internal compiler/storage invariants.

## Maintainers

### Code generation (`//go:generate`)

Generated lookup tables (Unicode normalization, case folding, RegExp properties, CLDR/collation/
word-break data, calendar tables, `xmath` pow tables, and IANA/Windows time zone tables) are driven
by `//go:generate` directives. Run `go generate ./...` (or target a specific package) to regenerate
them; because `internal/datetime/zonename_windows.go` is Windows-gated, regenerate the Windows time
zone mapping table with:

```sh
GOOS=windows go generate ./internal/datetime
```

### Build tags

- `ekumavalidate`: Enables static bytecode validation (`(*bytecode.Func).Validate`) and runtime
  interpreter invariant checks (`validateExec`).
- `quickjs_jit` (in the separate `_bench` module): Enables `go-quickjs`'s experimental JIT backend
  on supported targets (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`).

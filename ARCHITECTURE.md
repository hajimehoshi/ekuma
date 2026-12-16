# Architecture

Ekuma is a pure-Go ECMAScript engine built around a register-based bytecode interpreter without a
JIT. This document describes the package layering, runtime representations, compilation and
execution pipeline, cooperative cancellation model, and static invariant tests.

## Package layering and effect boundaries

The core packages form a strict directed acyclic graph:

```text
internal/poll, internal/wtf8, internal/shortstrings, internal/numconv, internal/srcpos
  -> internal/storage
    -> internal/quiet
      -> internal/engine  <-- internal/bytecode <-- internal/compiler <-- internal/parser <-- internal/ast
        -> internal/builtin
          -> ekuma (root public API)
```

Supporting packages follow the same direction:

- **Leaf primitives**: `internal/poll` defines cooperative interruption polling; `internal/wtf8`
  implements WTF-8 strings; `internal/shortstrings` packs short strings into a 64-bit word;
  `internal/numconv` implements ECMAScript number parsing and formatting; `internal/srcpos` maps
  UTF-8 source offsets to 1-based lines and either code-point columns (`Position`, used for
  `SyntaxError` and stack frames) or UTF-16 code-unit columns (`SourceLine`).
- **Data layer (`internal/storage`)**: Defines `Value`, `Object`, `Shape`, inline caches, packed
  arrays, and string/BigInt representations. Nothing in `storage` can execute JavaScript or host
  code. To prevent packages above `engine` from reaching into low-level object representation,
  `internal/engine/testdata/storagemembers.txt` lists the only `storage` functions, variables,
  methods, and fields that `builtin` and higher packages may use.
- **Non-reentrant operations (`internal/quiet`)**: Holds realm-bound helpers and fast-path built-in
  kernels that allocate or mutate objects without ever calling JavaScript or host callbacks. Because
  `quiet` cannot import `engine`, non-reentrancy is enforced at compile time rather than by
  convention.
- **Virtual machine (`internal/engine`)**: Implements the agent, realms, call frames, abstract
  operations, module loading/linking/evaluation, promise jobs, and the three-tier interpreter loop.
  `internal/modulegraph` provides the generic module export-resolution graph used by `engine`.
- **Standard library (`internal/builtin`)**: Registers the ECMAScript built-in objects and methods on
  top of `engine`, `quiet`, and the allowlisted `storage` surface.
- **Optional `Intl` (`intl`, `internal/intl/*`, `internal/builtin/intl`)**: `intl` registers
  ECMA-402 and locale-aware hooks at init time. Importing `ekuma` without `intl` keeps CLDR and ICU
  data tables out of the binary, using the non-`intl` fallbacks in `internal/builtin`,
  `internal/temporal`, and `internal/engine` (`internal/nointl` is a test-only package verifying
  non-`intl` behavior).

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
string concatenation avoids quadratic copying through three builder modes on exclusively owned
(`objExclusive`) string registers:

- **Exclusive append builders**: Grow a backing `strings.Builder` in place while only one register
  holds the string; sealing or aliasing freezes the buffer into an immutable string.
- **Reversed head builders (`objReversed`)**: Support repeated prepends (`s = prefix + s`) in
  amortized O(1) by appending reversed bytes and un-reversing lazily on read.
- **Deque builders**: Handle mixed prepend and append sequences without repeated full-buffer shifts.

## Frontend and bytecode pipeline

Source text flows through `srcpos` -> `parser` -> `ast` -> `compiler` -> `bytecode`:

1. `internal/parser` lexes and parses scripts, modules, eval code, and function bodies into the
   `internal/ast` tree, tracking offsets via `internal/srcpos` and polling `poll.Poller` on large
   inputs.
2. `internal/compiler` performs scope analysis, lexical/var binding resolution, upvalue capture,
   constant folding, and peephole fusion to emit `bytecode.Func` and `bytecode.Module` records.
3. Each `bytecode.Instr` is a fixed 16-byte struct (`Op`, `FuseNext`, `Flags`, `FuseCompound`, and
   three `int32` operands `A`, `B`, `C`). Strict-mode variants share opcodes via `FlagStrict`.
   Instructions needing more than three operands are followed immediately by an `OpExtra` word.
4. `FuseNext` and `FuseCompound` mark adjacent pair and triple instruction sequences (such as
   property-read chains, index-and-increment, multiply-add, or property-read-modify-write) that the
   interpreter can execute without intermediate dispatch.
5. Before finishing a function, the compiler runs `bytecode.TrimClear`, a compile-time liveness
   pass that computes the smallest register prefix that must be cleared on frame entry to prevent
   observing stale values from reused register windows.
6. Building or testing with `-tags=ekumavalidate` enables static bytecode validation
   (`bytecode.Validate`) and runtime execution checks (`validateExec`) across instructions,
   operands, caches, and string invariants.

## Three-tier interpreter execution

`internal/engine` manages call frames and stack storage in `frame.go` and runs bytecode across three
tiers in `execfast.go`, `quietexec.go`, and `interp.go`:

1. **Fast tier (`execFast` in `execfast.go`)**: A strictly call-free hot loop handling arithmetic,
   comparisons, branches, local register moves, cached property accesses, and packed array accesses.
   Keeping `execFast` completely free of Go function calls prevents the Go compiler from spilling hot
   interpreter state (`fp`, `pc`, `regs`, `code`) to the stack. When an instruction needs a helper
   call, allocation, or slow path, `execFast` returns the current frame state to `exec`.
2. **Quiet tier (`execQuiet` in `quietexec.go`)**: Handles instructions and built-in method kernels
   that may allocate or invoke Go helpers in `internal/quiet` and `internal/storage`, but are
   guaranteed never to reenter JavaScript or host callbacks. Because the call stack and register
   backing slice cannot grow or move during a quiet step, `execQuiet` executes multiple instructions
   in sequence without reloading frame slices on every step.
3. **General tier (`exec` in `interp.go`)**: Handles calls, returns, closures, exception unwinding,
   dynamic scopes, generators, async functions, proper tail calls, and slow-path abstract
   operations.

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
When a context-free exported Go API requires a statically poll-free path (enforced by
`TestContextFreeAPINoPoll`), name the dedicated helper with an `Unpolled` suffix (such as
`wtf8.CloneUnpolled` or `RealmPart.InternUnpolled`) and restrict its use to those context-free
paths.

When the active `context.Context` is cancelled, an internal invariant fails with `*InternalError`,
or a host callback panics or calls `runtime.Goexit`, the interpreter unwinds to the outermost host
boundary and permanently **poisons** the `VM`. Poisoning prevents further execution on a VM whose
internal frames, caches, or partial mutations may be inconsistent: subsequent execution calls panic,
while context-free inspection of already-obtained values and errors remains safe and race-free.

## Static boundary and invariant test suite

Architectural invariants are enforced automatically by static AST, `go/types`, and binary DWARF
tests in `internal/engine/`:

- `fastpath_test.go`: Disassembles/inspects `execFast` (via `objdump` and DWARF) to verify the hot
  loop remains call-free and free of unexpected register spills.
- `quietboundary_test.go`: Verifies that `internal/quiet` and quiet methods cannot reach code that
  executes JavaScript or host callbacks, and cannot bypass exotic property lookup semantics.
- `contextboundary_test.go`: Enforces that the active `ExecutionContext` and cancellation context
  only cross host and dispatch boundaries through audited paths.
- `storageborder_test.go`: Verifies that packages above `internal/engine` only reference `storage`
  members listed in `internal/engine/testdata/storagemembers.txt`.
- `safetyboundary_test.go`, `safetypoll_test.go`, `safetyalloc_test.go`, `safetyconv_test.go`:
  Enforces frame invariants, polling coverage on unbounded loops and bulk operations, recursion
  depth guards, allocation bounds, numeric conversion boundaries, and string/value ownership rules.
- `intlboundary_test.go`: Enforces `Intl` isolation and audited locale/region access patterns across
  `internal/intl/*` and `internal/builtin/intl`.

### Where to add regression tests

- **JavaScript-observable behavior**: Add a script test under [`testdata/scripts/`](testdata/scripts/README.md)
  whenever JavaScript can observe the behavior under test, even for internal package changes.
- **Host API and internal invariants**: Add Go unit tests (`package <pkg>_test`) for Go API
  contracts, cancellation/poisoning behavior, concurrency, and internal compiler/storage invariants.

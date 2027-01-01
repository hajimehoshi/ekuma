# Notes on behavior

- Where ECMA-402 conflicts with other specifications, data or implementations, `Intl` follows
  ECMA-402. CLDR and UTS #35 decide what ECMA-402 leaves open, ahead of ICU and other engines.
  For example, `Intl.DateTimeFormat` takes the field order of a CLDR pattern, but shows the
  calendar year where the pattern has the week-based year `Y`.
- `Date`, `Temporal`, and `Intl.DateTimeFormat` use the rules of `time.Local` or the location
  passed to `VM.SetTimeZone` when it has an IANA identifier. For these locations, `Date` strings
  preserve the offset sign even for offsets shorter than a minute (for example, `GMT-0000`
  for 52 seconds west of UTC). Otherwise, `Date` truncates offsets
  to whole minutes and `Temporal` and `Intl` use the current offset as the default time zone.
  `Date.parse` recognizes custom zone names as rendered by `Date.prototype.toString`, including
  replacement characters for invalid UTF-8. As an implementation-defined extension, `Date.parse`
  and the single-string `Date` constructor also accept compact numeric UTC offsets (`±HHMM`, such
  as `-0700`) in ISO-style date-time strings where `±HH:MM` is accepted, trailing legacy time zone
  abbreviations or offsets after space-separated date-time strings (such as
  `1979-01-11 08:00 GMT`), hyphen-separated month dates (such as `01-Jan-2000`), two-part slash
  dates with a separate year (`01/01 2000`), and three-digit legacy UTC offsets (`GMT-123`).
- Unicode identifiers, `RegExp` properties and case folding, `String` case mapping and
  normalization, and `Intl` character classification and segmentation use Ekuma's bundled
  Unicode tables rather than Go's standard library `unicode` package at runtime. By default,
  each VM uses the build toolchain's `unicode.Version` clamped to Ekuma's highest supported
  version. `NewVM` with `VMOptions.UnicodeVersion` (and `ParseUnboundScriptWithOptions` /
  `ParseUnboundModuleWithOptions` with `ParseOptions.UnicodeVersion`) selects any version
  reported by `SupportedUnicodeVersions` per VM; binding an unbound script or module to a VM
  with a different Unicode version panics. Supported Unicode versions track Ekuma's supported
  Go versions (`go.mod`'s minimum Go version onward), and older Unicode versions may be dropped
  when `go.mod`'s minimum Go version is raised.
- Built-in IANA time zone and link tables track a pinned tzdata release, while transition rules
  come from the host OS or Go's `time.LoadLocation` (`zoneinfo`) source. Starting with tzdata
  `2026d` (Ekuma pins `2026f`), `CST6CDT`, `EST5EDT`, `MST7MDT`, and `PST8PDT` are standalone
  primary zones rather than links to US city zones, matching IANA and Test262. With `GOOS=js`,
  the host's `Intl.DateTimeFormat` must also recognize the zone, and local `Date` operations use
  the JavaScript host's `Date` by default, deriving the host offset from its local date-time
  fields.
- Without [Intl](../README.md#intl), `Temporal` supports only the `iso8601` calendar, the `toLocale*String`
  methods of `Date` use a fixed English format and those of numbers ignore the locale,
  `localeCompare` compares normalized code units, and case conversion ignores the locale.
- Locale-sensitive case conversion applies the string length limit to the final mapped string.
- `Intl.Collator` follows CLDR root collation and locale tailorings. In the root, Ekuma sorts
  Han by code point and ICU sorts by radical and stroke. Collation data stays at UCA 17 / CLDR
  48.2, so letters new in Unicode 18 have no specific weights under Unicode 18.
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
  It also resolves `availableFormats` through standard CLDR locale inheritance up to the root
  locale (matching CLDR's resolved JSON data and UTS #35 Part 4 skeleton matching), so a
  root-inherited exact skeleton takes precedence over a distance-1 locale-specific skeleton
  where ICU's `DateTimePatternGenerator` skips root entries whose base skeleton is already
  present in the locale.
- `Intl.DateTimeFormat.prototype.formatRange` selects interval patterns from the resolved
  single-date pattern (as ECMA-402 requires and browsers do), whereas ICU's `DateIntervalFormat`
  fixtures test raw input skeletons directly. It also preserves `shortOffset`/`longOffset` time
  zone names and distinguishes flexible `dayPeriod` values within the same AM/PM half. In a
  format with a time or time zone name, it adds the era, year, month or day that distinguishes
  the endpoints even with seconds or without time fields, where ICU leaves them out, and it keeps
  a requested `2-digit` month or day where ICU uses the locale's width.
  Across DST fall-back transitions, `formatRangeToParts` keeps distinct time zone names or
  offsets when the formatted local date and time would otherwise collapse to a single
  `"shared"` value.
- `Intl.ListFormat.prototype.format` and `formatToParts` accept at most 2^19 (524,288) elements
  (closing the iterator and throwing a `RangeError` once exceeded) and materialize at most 2^20
  (1,048,576) parts (throwing a `RangeError` once exceeded).
- `Intl.NumberFormat.prototype.formatToParts` and `formatRangeToParts` materialize at most 2^20
  (1,048,576) parts, throwing a `RangeError` once exceeded.
- `Intl.NumberFormat.prototype.formatRange` emits `approximatelySign` for collapsed negative
  `accounting` currency ranges (such as `~($1.00)`), where ICU omits it, and keeps compact affixes
  and bidi-wrapped signs or single-character symbols on both endpoints where ICU collapses them.
- `Intl.PluralRules` walks right-to-left subtag truncation to `"und"` rather than general
  `parentLocales`, matching CLDR 49's empty `plurals` `parentLocales` component (so locales such
  as `hi-Latn` and `pt-AO` inherit from `hi` and `pt` rather than `en-IN` and `pt-PT`).
- Best-fit locale matching keeps the lookup match of a request whose script is too far from
  every available locale, such as `ha` for `ha-Arab`, where ICU selects the default locale.
- Property inline caches on live functions may retain a small bounded number of the most recently
  observed object shapes, prototypes, and holders in the same realm. Inline caches reject directly
  caching foreign-realm shapes, foreign-realm or bound functions, and exotic or internal objects,
  but same-realm objects retained as prototypes or holders may still transitively retain values
  reachable through their own properties, internal slots, or host data until pruned or evicted.
  Stale or newly cross-realm entries are pruned lazily on subsequent execution after prototype or
  slot-storage epoch changes, or cleared when dynamic code caches are swept across GC cycles.
- Internal weak tables and caches (including shape transition tables, interned string tables,
  compiled dynamic code caches, and `WeakMap`/`WeakSet` metadata) are pruned lazily on later
  operations once Go GC cycles have elapsed rather than reclaimed deterministically on every
  deletion or GC cycle.
- Suspended non-arrow generators, `async` functions, and `async` generators retain their `this`
  receiver until completion (for `Error.stack` receiver formatting), while `async` arrow functions
  do not retain the call's `this` argument.
- Iterative prototype walks (`for-in`, `Object.prototype.isPrototypeOf`, `instanceof`,
  `Object.prototype.__lookupGetter__`, and `Object.prototype.__lookupSetter__`) cap the number of
  `Proxy` hops at the engine depth limit (`MaxEngineDepth`, 400 on non-Wasm targets and 300 on
  Wasm) and throw a `RangeError` once exceeded, stopping cyclic or unbounded `Proxy` prototype
  chains; ordinary non-`Proxy` prototype chains are not subject to this cap.
- On 32-bit and WebAssembly targets (`limits.SmallAddressSpace`), dense array backing storage
  (boxed `[]Value`, packed `[]int32`, and packed `[]float64`) is capped at 2^25 (33,554,432)
  elements, strings are capped at 2^27 - 1 bytes (vs 2^30 - 1 on 64-bit targets), and
  `ArrayBuffer` lengths are capped at 2^30 bytes (vs 2^32 - 1 on 64-bit targets). Direct element
  writes (`a[i] = v`, `Object.defineProperty`) transition to sparse storage past the dense limit
  across both boxed and packed representations (supporting indices up to 2^32 - 2), while dense
  bulk operations (`Array.prototype.push` on plain dense arrays, `Array.prototype.fill` from a
  dense prefix, and dense array builders such as array spread, `Array.from`, `Array.of`, `concat`,
  `slice`, `map`, `filter`, `flat`, `flatMap`, `toReversed`, `toSpliced`, `with`, and `toSorted`)
  throw a `RangeError` (closing any active iterator per ECMA-262) when their dense output would
  exceed the limit.
- A BigInt has at most 2^30 bits, as in V8: an operation or a conversion whose result would be
  larger throws a RangeError, and a larger literal is a SyntaxError. `VM.ValueOf` panics for a
  larger `*big.Int`, and a `Func` that returns one throws a RangeError.
- During JavaScript execution, Ekuma runs multi-word BigInt division, remainder, and base
  conversion under Go's `crypto/subtle.WithDataIndependentTiming`.
- `RegExp` compilation caps pattern AST nodes (`MaxRegExpNodes`, 500,000 on non-Wasm targets
  and 250,000 on Wasm) and compiled instructions (`MaxRegExpInsts`, 500,000 on non-Wasm targets
  and 450,000 on Wasm), throwing a `SyntaxError` if either limit is exceeded.
- A `RegExp` match whose backtracking state grows past a fixed limit throws a RangeError; a
  pattern that repeats a group or an alternation over a subject of several hundred thousand
  characters can reach it.
- Unicode-aware (`u` and `v`) regular expressions enable `\A`, `\z`, and `\Z` buffer boundary
  assertions per the Stage 3 RegExp Buffer Boundaries proposal, while non-Unicode patterns
  preserve legacy Annex B identity escapes.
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
  enclosing sloppy function instead. Frameless built-in forwarding functions
  (`Function.prototype.call`, `Function.prototype.apply`, `Reflect.apply`, and
  `Reflect.construct`) are transparent to `caller` lookup rather than causing `caller` to return
  `null`. A proper tail call from strict code leaves no frame of the
  strict function, so the function that it calls sees the caller of the strict function instead.
- A `WeakMap` or `WeakSet` entry is stored with its key, since Go's garbage collector has no
  ephemerons. A value that refers back to its `WeakMap` therefore keeps the map alive for as long
  as the key is alive.
- An indefinite `Atomics.waitAsync` waiter is held by its agent until notified or until its
  `SharedArrayBuffer` becomes unreachable. If a Promise reaction attached to the waiter's promise
  captures that `SharedArrayBuffer`, the waiter entry and buffer keep each other alive until
  notified or the VM is discarded, and `VM.AwaitJobs` continues to wait while the waiter remains
  live. Both synchronous `Atomics.wait` and `Atomics.waitAsync` treat finite timeouts whose
  deadline would exceed the clamped system clock upper bound as non-expiring rather than spinning.
- When a `Map` or `Set` is compacted, an unfinished iterator keeps the positions of deleted
  entries until its next step so it can resume in insertion order.
- Top-level `Value` and `*ScriptError` ownership checks run before entering the VM boundary, while
  values nested inside `[]any` or `map[string]any` and wrapped `*ScriptError` chains are validated
  during interrupt-polled conversion inside the boundary.
- `ParseScript`, `ParseUnboundScript`, `ParseModule`, `ParseUnboundModule`, and `ParseJSONModule`
  may retain slices of the input `src` string. Callers passing a small slice of a much larger
  backing string can pass `strings.Clone(src)` to release the backing array.
- `Array.prototype.sort` returns the converted receiver immediately after reading `length` when
  the length is less than two, without reading, writing, or deleting indexed properties, per
  ECMA-262 `Array.prototype.sort` step 4 (`Array.prototype.toSorted` still reads element `0` to
  build the returned array).

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
)

// rawWTF8BuilderAllowlist lists non-test functions and struct fields in internal/builtin/...
// and internal/json that intentionally instantiate a raw wtf8.Buffer or wtf8.Builder.
var rawWTF8BuilderAllowlist = map[string]string{
	"json.Parser.buf": "reusable JSON string buffer bounded by input length and released via Buffer.Release",
}

func rawWTF8BuilderType(t types.Type, rawBuf, rawBld types.Object) (string, bool) {
	if t == nil {
		return "", false
	}
	for {
		switch u := types.Unalias(t).(type) {
		case *types.Array:
			t = u.Elem()
		case *types.Slice:
			t = u.Elem()
		case *types.Named:
			if u.Obj() == rawBuf {
				return "wtf8.Buffer", true
			}
			if u.Obj() == rawBld {
				return "wtf8.Builder", true
			}
			return "", false
		default:
			return "", false
		}
	}
}

// TestLimitedWTF8Builders checks that functions and types in internal/builtin/... and
// internal/json do not instantiate raw wtf8.Buffer or wtf8.Builder outside an explicit
// allowlist, ensuring bounded JS string construction uses LimitedBuffer or LimitedBuilder.
func TestLimitedWTF8Builders(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var rawBuf, rawBld types.Object
		for _, p := range prog.pkgs {
			if p.path == modulePath+"/internal/wtf8" {
				rawBuf = p.pkg.Scope().Lookup("Buffer")
				rawBld = p.pkg.Scope().Lookup("Builder")
				break
			}
		}
		if rawBuf == nil || rawBld == nil {
			t.Fatal("wtf8.Buffer or wtf8.Builder not found")
		}

		usedAllow := map[string]bool{}
		report := func(p *checkedPackage, pos ast.Node, owner, kind string) {
			if rawWTF8BuilderAllowlist[owner] != "" {
				usedAllow[owner] = true
				return
			}
			t.Errorf("%v: %s instantiates raw %s; use wtf8.LimitedBuffer or wtf8.LimitedBuilder", p.fset.Position(pos.Pos()), owner, kind)
		}

		for _, p := range prog.pkgs {
			pkgRel := strings.TrimPrefix(p.path, modulePath+"/internal/")
			if pkgRel != "json" && pkgRel != "builtin" && !strings.HasPrefix(pkgRel, "builtin/") {
				continue
			}
			for _, file := range p.files {
				for _, decl := range file.Decls {
					switch d := decl.(type) {
					case *ast.GenDecl:
						for _, spec := range d.Specs {
							switch s := spec.(type) {
							case *ast.TypeSpec:
								if st, ok := s.Type.(*ast.StructType); ok && st.Fields != nil {
									for _, f := range st.Fields.List {
										kind, bad := rawWTF8BuilderType(p.info.TypeOf(f.Type), rawBuf, rawBld)
										if !bad {
											continue
										}
										if len(f.Names) == 0 {
											owner := pkgRel + "." + s.Name.Name + "." + kind
											report(&p, f.Type, owner, kind)
											continue
										}
										for _, name := range f.Names {
											owner := pkgRel + "." + s.Name.Name + "." + name.Name
											report(&p, name, owner, kind)
										}
									}
								} else if kind, bad := rawWTF8BuilderType(p.info.TypeOf(s.Type), rawBuf, rawBld); bad {
									owner := pkgRel + "." + s.Name.Name
									report(&p, s, owner, kind)
								}
							case *ast.ValueSpec:
								for _, name := range s.Names {
									if obj := p.info.Defs[name]; obj != nil {
										if kind, bad := rawWTF8BuilderType(obj.Type(), rawBuf, rawBld); bad {
											owner := pkgRel + "." + name.Name
											report(&p, name, owner, kind)
										}
									}
								}
							}
						}
					case *ast.FuncDecl:
						if d.Body == nil {
							continue
						}
						owner := shortOwner(&p, d)
						ast.Inspect(d.Body, func(n ast.Node) bool {
							switch n := n.(type) {
							case *ast.ValueSpec:
								for _, name := range n.Names {
									if obj := p.info.Defs[name]; obj != nil {
										if kind, bad := rawWTF8BuilderType(obj.Type(), rawBuf, rawBld); bad {
											report(&p, name, owner, kind)
										}
									}
								}
							case *ast.CompositeLit:
								if kind, bad := rawWTF8BuilderType(p.info.TypeOf(n), rawBuf, rawBld); bad {
									report(&p, n, owner, kind)
								}
							case *ast.CallExpr:
								if len(n.Args) == 0 {
									return true
								}
								id, ok := ast.Unparen(n.Fun).(*ast.Ident)
								if !ok {
									return true
								}
								bi, ok := p.info.Uses[id].(*types.Builtin)
								if !ok || (bi.Name() != "new" && bi.Name() != "make") {
									return true
								}
								if kind, bad := rawWTF8BuilderType(p.info.TypeOf(n.Args[0]), rawBuf, rawBld); bad {
									report(&p, n, owner, kind)
								}
							case *ast.StructType:
								if n.Fields != nil {
									for _, f := range n.Fields.List {
										if kind, bad := rawWTF8BuilderType(p.info.TypeOf(f.Type), rawBuf, rawBld); bad {
											report(&p, f.Type, owner, kind)
										}
									}
								}
							}
							return true
						})
					}
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(rawWTF8BuilderAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no rawWTF8BuilderAllowlist entry", name)
			}
		}
	})
}

// boundedBulkStdlibAllowlist lists non-test functions in JS-input-facing runtime packages whose
// direct calls to bulk stdlib functions or Grow have been verified to operate on bounded inputs
// or capped chunks.
var boundedBulkStdlibAllowlist = map[string]string{
	// ekuma
	"ekuma.enterSyncValueMap":        "host-supplied synthetic module export names",
	"ekuma.Realm.newSyntheticModule": "host-supplied synthetic module export names",
	"ekuma.VM.objectOfUnpolled":      "sorts Go map keys bounded by maxValueElements",
	"ekuma.VM.mapProperties":         "sorts Go map keys bounded by maxValueElements",
	"ekuma.VM.checkContainerCycle":   "bounded by maxValueDepth container nesting stack",
	"ekuma.ParseUnboundModule":       "clones host-supplied module name",
	"ekuma.Realm.newModule":          "clones host-supplied module name",

	// internal/runtime/internal/heap
	"runtime/internal/heap.ComparisonBudget.SameValueZero":    "compares at most poll.Interval bytes per call to slices.Equal",
	"runtime/internal/heap.RealmJoinStrings":                  "Grow capped to poll.Interval (64 KiB)",
	"runtime/internal/heap.RealmPart.joinPackedNumbers":       "Grow capped to poll.Interval (64 KiB)",
	"runtime/internal/heap.RealmPart.joinShort":               "bounded to short joined strings (<= 256 bytes)",
	"runtime/internal/heap.NewBigInt":                         "clones shrunk BigInt words bounded by MaxBigIntBits",
	"runtime/internal/heap.formatStack":                       "exact sum of clipped fields bounded by MaxStringLength",
	"runtime/internal/heap.ObjectTakeDataProperties":          "clones object property slot slice",
	"runtime/internal/heap.RealmCloneOrdinaryObject":          "clones ordinary object property slot slice",
	"runtime/internal/heap.SpaceBuiltinHolders":               "clones fixed built-in holder table",
	"runtime/internal/heap.SortUint32":                        "sorts <= poll.Interval uint32 elements; larger slices use polled radix sort",
	"runtime/internal/heap.RealmPart.appendPackedJSONNumbers": "Grow capped to 65536 and maxLen before polled formatting loop",
	"runtime/internal/heap.Shape.AppendEnumerableKeys":        "grows key slice by shared shape count (<= PrivateShapeThreshold)",
	"runtime/internal/heap.ObjectReserveSlots":                "grows object property slot slice",
	"runtime/internal/heap.growValues":                        "grows by append only below maxDenseValueSliceLen/4 values",

	// internal/runtime/collection
	"runtime/collection.Table.trimBlocks": "shrink-clones block pointer table when <= cap/4",

	// internal/runtime/quiet (all guarded by maxRegExpKernelBytes = 64 KiB)
	"runtime/quiet.literalByteIndex":          "bounded to maxRegExpKernelBytes (64 KiB)",
	"runtime/quiet.StringReplaceKernel":       "bounded to maxRegExpKernelBytes (64 KiB)",
	"runtime/quiet.replaceOnce":               "bounded to maxRegExpKernelBytes (64 KiB)",
	"runtime/quiet.replaceLiteralRegExp":      "bounded to maxRegExpKernelBytes (64 KiB)",
	"runtime/quiet.replaceRegExp":             "bounded to maxRegExpKernelBytes (64 KiB)",
	"runtime/quiet.scanSubstitutionASCII":     "bounded to maxRegExpKernelBytes (64 KiB)",
	"runtime/quiet.replaceOnceSubst":          "bounded to maxRegExpKernelBytes (64 KiB)",
	"runtime/quiet.replaceLiteralRegExpSubst": "bounded to maxRegExpKernelBytes (64 KiB)",
	"runtime/quiet.replaceRegExpSubst":        "bounded to maxRegExpKernelBytes (64 KiB)",

	// internal/runtime/engine
	"runtime/engine.ExecutionContext.concatStringASCIIBytes":             "bounded to short ASCII byte suffix",
	"runtime/engine.ExecutionContext.concatASCIIBytesString":             "bounded to short ASCII byte prefix",
	"runtime/engine.ExecutionContext.ConcatStrings":                      "exact checked output length after polled size sum",
	"runtime/engine.joinGuard.enter":                                     "bounded by call stack recursion depth",
	"runtime/engine.ExecutionContext.CreateSyntheticModule":              "sorts host-supplied export names",
	"runtime/engine.Module.evaluationList":                               "bounded by module graph size",
	"runtime/engine.Module.asyncTransitiveDependencies":                  "slices.Contains bounded to minListedSet (16)",
	"runtime/engine.ExecutionContext.asyncModuleExecutionFulfilled":      "sorts async parent module list",
	"runtime/engine.ExecutionContext.dynamicImportAttributes":            "sorts import attributes list",
	"runtime/engine.ExecutionContext.sortIndexKeys":                      "sorts object index keys",
	"runtime/engine.ExecutionContext.regExpLiteralFor":                   "bounded to short literal cache",
	"runtime/engine.ExecutionContext.arith":                              "BigInt ops guarded by CheckBigIntBits and MaxBigIntResultBits",
	"runtime/engine.ExecutionContext.applyDecoratorsToElementDefinition": "reverses element decorator initializers (bounded by decorator syntax count)",
	"runtime/engine.ExecutionContext.growNatives":                        "grows native call frame slice capped to maxNatives",
	"runtime/engine.compileModuleCode":                                   "clones host-supplied module file name",
	"runtime/engine.compileScriptCode":                                   "clones host-supplied script file name",
	"runtime/engine.ParseUnboundScript":                                  "clones host-supplied script file name",

	// internal/builtin
	"builtin.stringOption":          "slices.Contains over small fixed option list",
	"builtin.escapeRegExpPattern":   "chunked by mapChunk (64 KiB) with Grow capped to mapChunk",
	"builtin.prepareRegExpEscape":   "Grow capped to mapChunk (64 KiB)",
	"builtin.padASCIIString":        "Grow capped to poll.Interval before polled writes",
	"builtin.stringHTMLNative":      "chunked by mapChunk (64 KiB)",
	"builtin.mapASCIICase":          "Grow capped to mapChunk (64 KiB)",
	"builtin.mapInChunksLimited":    "Grow capped to mapChunk (64 KiB)",
	"builtin.repeatString":          "small fast path (<= repeatChunk) or polled chunk loop",
	"builtin.validateUnit":          "slices.Contains over fixed Temporal unit list",
	"builtin.getDifferenceSettings": "slices.Contains over fixed Temporal unit list",
	"builtin.searchBits":            "chunked by PollChunk in typed array search",
	"builtin.joinIntTypedArray":     "Grow capped to poll.Interval (64 KiB)",
	"builtin.encodeInChunks":        "Grow bounded by checkStringLength(cx, size) and polled before Grow and every 64 KiB chunk",
	"builtin.uriEncode":             "Grow capped to uriRun (64 KiB)",
	"builtin.uriDecodeRun":          "chunked to uriRun (64 KiB) by uriDecode",
	"builtin.escape":                "Grow capped to escapeRun (64 KiB)",
	"builtin.unescapeRun":           "chunked to uriRun (64 KiB) by unescape",

	// internal/builtin/intl
	"builtin/intl.createCollator":         "clones short cached locale string (<= maxCachedLocaleLen)",
	"builtin/intl.stringLocaleCaseNative": "slices.Contains over fixed 2-letter language list",
	"builtin/intl.mapAtStarters":          "Grow capped to caseChunk (64 KiB)",
	"builtin/intl.replaceAll":             "Grow capped to caseChunk (64 KiB)",
	"builtin/intl.lithuanianDots":         "Grow capped to caseChunk (64 KiB)",
	"builtin/intl.lithuanianUndot":        "Grow capped to caseChunk (64 KiB)",
	"builtin/intl.turkicLowerI":           "Grow capped to caseChunk (64 KiB)",
	"builtin/intl.displayNamesData.of":    "guarded by length bounds (region <= 3, script == 4, currency == 3)",
	"builtin/intl.greekUpper":             "ContainsRune over tiny fixed Greek accent table",
	"builtin/intl.newLocale":              "bounded subtag options (<= 4 chars) and small keyword slice",
	"builtin/intl.setDigitOptions":        "slices.Contains over fixed rounding mode list",
	"builtin/intl.createNumberFormat":     "currency code validated to 3 ASCII letters; small option list",

	// internal/json
	"json.Stringifier.stringify": "strings.Repeat bounded to maxGap (10 spaces)",

	// internal/temporal
	"temporal.Int128.mul":                     "128-bit fixed-width integer arithmetic",
	"temporal.Int128.quoRem":                  "128-bit fixed-width integer arithmetic",
	"temporal.Int128.Big":                     "128-bit fixed-width integer arithmetic",
	"temporal.Int128FromBig":                  "128-bit fixed-width integer arithmetic",
	"temporal.TimeZone.namedEpochNanoseconds": "bounded to <= 2 IANA transition candidates",

	// internal/intl/collate
	"intl/collate.decodeTailoring":                 "clones fixed CLDR tailoring table",
	"intl/collate.CompareRootShiftedQuaternary":    "used only by ICU conformance harness",
	"intl/collate.complexCandidates.longestPrefix": "compares short CLDR contraction prefix (<= 8 runes)",
	"intl/collate.complexCandidates.find":          "compares short CLDR contraction entry (<= 8 runes)",
	"intl/collate.matchComplex":                    "compares short CLDR contraction entry (<= 8 runes)",
	"intl/collate.appendNFD":                       "Grow capped to maxGrow (64 KiB) before polled loop",
	"intl/collate.Collator.generate":               "Grow capped to maxGrow (64 KiB) before polled loop",
	"intl/collate.isTailoringHot":                  "scans fixed-size MRU hot prefix (tailoringMRUHot = 4)",

	// internal/intl/date (all operate on small fixed CLDR patterns/skeletons/zones)
	"intl/date.localeData.tables":          "scans short CLDR format pattern",
	"intl/date.sortedKeys":                 "sorts small CLDR pattern table keys",
	"intl/date.webCompatible":              "operates on short CLDR date pattern",
	"intl/date.Formatter.field":            "pads fractional second to <= 9 digits",
	"intl/date.dayPeriodRulesOf":           "scans short CLDR day-period locale key",
	"intl/date.newGenerator":               "sorts fixed CLDR available formats table",
	"intl/date.newIntervalInfo":            "operates on short CLDR interval pattern",
	"intl/date.intervalInfo.bestSkeleton":  "operates on short CLDR skeleton",
	"intl/date.rangeFormat.normalizeHours": "operates on short CLDR skeleton",
	"intl/date.splitSkeleton":              "operates on short CLDR skeleton",
	"intl/date.replaceUnquotedFields":      "operates on short CLDR pattern",
	"intl/date.fieldInSkeleton":            "operates on short CLDR skeleton",
	"intl/date.splitMessage":               "operates on short CLDR message pattern",
	"intl/date.pattern.hasLiteralRune":     "operates on short CLDR pattern",
	"intl/date.pattern.clone":              "clones short CLDR pattern slice",
	"intl/date.zoneFormatter.exemplarCity": "operates on bounded IANA time zone ID",
	"intl/date.localeDataFor":              "clones bounded CLDR locale and calendar cache keys on miss",
	"intl/date.localeChainFor":             "clones bounded CLDR locale cache key on miss",
	"intl/date.generatorFor":               "clones bounded CLDR generator cache keys on miss",
	"intl/date.NewFormat":                  "clones bounded CLDR format cache keys on miss",
	"intl/date.NewStyleFormat":             "clones bounded CLDR style format cache keys on miss",
	"intl/date.storeSpecificZoneCache":     "clones bounded CLDR time zone cache keys and values on miss",

	// internal/intl/displaynames
	"intl/displaynames.Names.Language": "uppercases 2-3 char region subtag",
	"intl/displaynames.replacePair":    "operates on short CLDR display-name pattern",

	// internal/intl/duration
	"intl/duration.separator": "operates on short CLDR time separator pattern",
	"intl/duration.decimal":   "trims bounded float decimal string",

	// internal/intl/list
	"intl/list.nextPlaceable":    "operates on short CLDR list pattern",
	"intl/list.makeSplitPattern": "operates on short CLDR list pattern",

	// internal/intl/locale
	"intl/locale.applyAlias":                  "operates on CLDR alias replacement (bounded)",
	"intl/locale.filterVariants":              "slices.Contains checks tiny CLDR alias rule variants inside polled loop",
	"intl/locale.replacementRegion":           "slices.Contains over small CLDR region list",
	"intl/locale.canonicalValue":              "lowercases 2-3 char CLDR subdivision region",
	"intl/locale.Tag.Canonicalize":            "clones Others (<= 33 singletons)",
	"intl/locale.localeFromConfig":            "trims host config locale string",
	"intl/locale.regionOfSubdivision":         "uppercases 2-3 char subdivision prefix",
	"intl/locale.collationsOf":                "sorts small CLDR collation list (<= 16 items)",
	"intl/locale.CalendarsOf":                 "slices.Contains over small CLDR calendar preference list",
	"intl/locale.Collations":                  "clones small CLDR collation list",
	"intl/locale.WeekInfoOf":                  "sorts <= 7 weekday entries",
	"intl/locale.TimeZones":                   "clones fixed IANA time zone list",
	"intl/locale.matcher.bestAvailableLocale": "truncates tag to maxAvailableLen before scanning",
	"intl/locale.fromHost":                    "operates on bounded host locale env var",
	"intl/locale.CanonicalizeUValue":          "operates on bounded U-extension option value",
	"intl/locale.ResolveLocale":               "slices.Contains over small supported extension values",

	// internal/intl/number
	"intl/number.compact.exponentForMagnitude": "counts zeros in short CLDR compact pattern",
	"intl/number.isOnlyZeros":                  "checks short CLDR compact pattern",
	"intl/number.Parse":                        "SetString bounded to maxBits = 1100 bits",
	"intl/number.Decimal.plain":                "called only for small compact/plural decimals",
	"intl/number.concatZeros":                  "small fast path (<= scanStep) or Grow capped to scanStep",
	"intl/number.concatWithDot":                "Grow capped to scanStep (64 KiB)",
	"intl/number.concatLeadingZeros":           "small fast path (<= scanStep) or Grow capped to scanStep",
	"intl/number.toRawPrecision":               "bounded by MaximumSignificantDigits (<= 21)",
	"intl/number.shiftPointForPlural":          "bounded by compact exponent shift (<= 15)",
	"intl/number.Formatter.unitPattern":        "trims short CLDR unit pattern",
	"intl/number.Transliterate":                "Grow capped to scanStep (64 KiB)",
	"intl/number.Formatter.digitParts":         "Grow capped to scanStep (64 KiB)",
	"intl/number.parsePattern":                 "scans short CLDR number pattern",
	"intl/number.parseAffix":                   "scans short CLDR number affix",
	"intl/number.Formatter.formatRangeParts":   "checks short CLDR range pattern",
	"intl/number.Digits.FormatToString":        "pads bounded fraction digits (<= 100)",
	"intl/number.NewFormatter":                 "clones bounded CLDR formatter cache keys on miss",
	"intl/number.defaultCompactFor":            "clones bounded CLDR locale cache key on miss",

	// internal/intl/plural
	"intl/plural.rules":          "clones bounded CLDR locale cache key on miss",
	"intl/plural.rangeTable":     "clones bounded CLDR locale cache key on miss",
	"intl/plural.parseCondition": "parses fixed CLDR plural rule",
	"intl/plural.parseRelation":  "parses fixed CLDR plural rule",
	"intl/plural.indexDot":       "chunked by pollChunk (64 KiB)",
	"intl/plural.trimLeftZeros":  "chunked by pollChunk (64 KiB)",
	"intl/plural.trimRightZeros": "chunked by pollChunk (64 KiB)",

	// internal/modulegraph
	"modulegraph.Node.Exports": "sorts exports with polled comparator",

	// internal/datetime
	"datetime.dayFromYearBig":     "fixed-width big.Int arithmetic on finite float64 year (<= 1024 bits)",
	"datetime.makeDayLarge":       "fixed-width big.Int arithmetic on finite float64 year (<= 1024 bits)",
	"datetime.scanner.legacyWord": "guarded by sc.pos-start <= len(\"september\") (9 bytes)",
	"datetime.zoneIDs":            "runs once via sync.Once over static IANA zone tables",
	"datetime.LoadZone":           "guarded by isZoneName (<= maxZoneNameLength = 64 bytes)",
	"datetime.primaryZoneID":      "guarded by isZoneName (<= maxZoneNameLength = 64 bytes)",

	// internal/intl/segment
	"intl/segment.Boundaries":      "clones small stack buffer (len < 32)",
	"intl/segment.isTrieHot":       "scans fixed-size MRU hot prefix (trieMRUHot = 4)",
	"intl/segment.propertiesTable": "runs once via sync.Once to inflate fixed embedded properties table",

	// internal/runtime/internal/heap
	"runtime/internal/heap.Shape.With":             "reachable from context-free VM/Realm APIs; copies flat-based shape table when transitioning past smallShapeSize",
	"runtime/internal/heap.hashLargeString":        "unpolled helper for context-free string table operations; polled paths use hashLargeStringPoller",
	"runtime/internal/heap.largeStringTable.sweep": "reachable from context-free VM.ValueOf; compacts shrunk weak string table",
	"runtime/internal/heap.sweptTable.sweep":       "reachable from context-free VM.ValueOf; compacts shrunk weak table",
	"runtime/internal/heap.shrunk":                 "compacts shrunk WeakMap/WeakSet table after entries drop below 1/4 capacity",

	// internal/runtime/engine (map shrinkage under mutex or GC cleanup)
	"runtime/engine.asyncWaiters.shrinkIndefiniteBlocks": "compacts shrunk Atomics waiter map under mutex lock",
	"runtime/engine.asyncWaiters.shrinkAll":              "compacts shrunk Atomics waiter map under mutex lock",
	"runtime/engine.finalizationQueue.collectRegistry":   "runs in Go runtime.AddCleanup goroutine; cannot poll",
	"runtime/engine.FinalizationRegistry.shrinkCells":    "compacts shrunk FinalizationRegistry map when live entries drop below 1/4 peak",
	"runtime/engine.FinalizationRegistry.shrinkTokens":   "compacts shrunk FinalizationRegistry map when live entries drop below 1/4 peak",

	// internal/waiterlist
	"waiterlist.Lists.compact": "compacts shrunk waiter map under Atomics mutex lock",

	// internal/wtf8
	"wtf8.loneSurrogateIndex":              "scans a single chunk bounded by pollChunk",
	"wtf8.Clone":                           "clones chunks bounded by pollChunk inside polled loop",
	"wtf8.CloneUnpolled":                   "explicit unpolled clone for context-free host APIs and bounded strings",
	"wtf8.IndexByte":                       "scans chunks bounded by pollChunk inside polled loop",
	"wtf8.ToLowerASCII":                    "pre-allocates builder for input already bounded by caller",
	"wtf8.ToValidUTF8":                     "pre-allocates builder for chunked polled conversion",
	"wtf8.ToClonedValidUTF8":               "pre-allocates builder for chunked polled conversion",
	"wtf8.fromValidUTF8":                   "converts bounded or context-free Go string to WTF-8",
	"wtf8.FromValidUTF8":                   "converts bounded or context-free Go string to WTF-8",
	"wtf8.Builder.grow":                    "internal builder growth; LimitedBuilder caps growth to Limit",
	"wtf8.Builder.OwnString":               "clones small builder string (<= 4096 bytes) to detach backing buffer",
	"wtf8.LimitedBuilder.TryWriteRepeated": "builds repeated chunk bounded by pollChunk",

	// internal/xstrings
	"xstrings.mapCase":       "pre-allocates builder capped by MaxStringLength inside polled loop",
	"xstrings.Index":         "searches chunks bounded by pollChunk inside polled loop",
	"xstrings.LastIndex":     "searches chunks bounded by pollChunk inside polled loop",
	"xstrings.indexByte":     "searches chunks bounded by pollChunk inside polled loop",
	"xstrings.lastIndexByte": "searches chunks bounded by pollChunk inside polled loop",

	// internal/srcpos
	"srcpos.Table.SourceLine": "trims CR/LF from diagnostic source line",
	"srcpos.hasByte":          "scans chunks bounded by pollChunk inside polled loop",
	"srcpos.lineStarts":       "scans chunks bounded by pollChunk inside polled loop",
	"srcpos.hasLineSeparator": "scans chunks bounded by pollChunk inside polled loop",

	// internal/bytecode
	"bytecode.validator.handlers": "ekumavalidate-only bytecode verifier",

	// internal/regexp
	"regexp.charSet.normalize":              "sorts Unicode range slices bounded by Unicode code point ranges",
	"regexp.buildFolds":                     "runs once via sync.Once to build static Unicode case-fold table",
	"regexp.foldClosure":                    "clones small Unicode case-fold equivalence class (<= 4 runes)",
	"regexp.Matcher.skip":                   "scans chunks bounded by pollChunk inside polled matcher loop",
	"regexp.indexByte2":                     "scans chunks bounded by pollChunk inside polled matcher loop",
	"regexp.indexFoldASCII":                 "scans chunks bounded by pollChunk inside polled matcher loop",
	"regexp.Matcher.skipLong":               "scans chunks bounded by pollChunk inside polled matcher loop",
	"regexp.index":                          "scans chunks bounded by pollChunk inside polled matcher loop",
	"regexp.starASCIIScan":                  "scans chunks bounded by pollChunk inside polled matcher loop",
	"regexp.Matcher.runASCII":               "scans chunks bounded by pollChunk inside polled matcher loop",
	"regexp.parser.parseAlternative":        "grows alternative slice proportionally to parsed pattern tokens",
	"regexp.parser.parseClassSetExpression": "clones character class set/strings after calling p.step",
	"regexp.parser.stringsNode":             "sorts and deduplicates string-property alternatives bounded by pattern or Unicode property table",
	"regexp.putCachedProperty":              "clones short Unicode property name key for bounded cache",
	"regexp.putCachedRawStringProperty":     "clones short Unicode property name key for bounded cache",
	"regexp.putCachedStringPropertyData":    "clones short Unicode property name key for bounded cache",
	"regexp.lookupStringPropertyData":       "sorts and deduplicates static Unicode property-of-strings table",
	"regexp.ParseFlags":                     "checks fixed 8-byte flag string",
	"regexp.Regexp.WholeLiteral":            "checks UTF-8 validity of compiled regexp literal",

	// internal/compiler
	"compiler.fn.appends":         "checks small slice of candidate registers in single basic block",
	"compiler.fn.canAccumulate":   "checks small slice of candidate registers in single basic block",
	"compiler.newCompiler":        "clones filename string for stack traces",
	"compiler.sameConst":          "compares constant pool payloads",
	"compiler.scope.sortedBinds":  "clones local scope binding slice for deterministic eval-scope emission",
	"compiler.declaredFunctions":  "reverses hoisted function list once per scope",
	"compiler.moduleRequests.add": "sorts and compares module import attributes per import declaration",
	"compiler.fn.findTarget":      "checks label slice on enclosing statement stack",
	"compiler.fn.isTail":          "checks small tail-position expression list",

	// internal/parser
	"parser.alloc":                       "grows AST arena slab bounded by parsed source size",
	"parser.listStack.alloc":             "grows AST arena slab bounded by parsed source size",
	"parser.parser.scanBlockComment":     "scans chunks bounded by pollBytes inside polled loop",
	"parser.parser.stripUnderscores":     "bounded by pollBytes or chunks large numeric literals with polling",
	"parser.parser.normalizeTemplateRaw": "pre-allocates builder bounded by template literal length inside polled loop",
	"parser.ParseFunction":               "pre-allocates builder bounded by parsed function source length",
	"parser.validateWTF8":                "validates chunks bounded by pollBytes inside polled loop",
	"parser.parser.hasEvalPrivateName":   "checks private names in enclosing class stack",
}

var boundedBulkStdlibAllowlistNotJS = map[string]string{
	"datetime.zoneNameFromPath": "scans host TZ env var or time.Local zoneinfo path",
}

var boundedBulkStdlibAllowlistJS = map[string]string{
	"datetime.addPlatformZoneIDs": "runs once via sync.Once over host Intl.supportedValuesOf(\"timeZone\")",
}

func isBulkStdlibTargetPkg(path string) bool {
	if path == modulePath || path == modulePath+"/intl" {
		return true
	}
	rel, ok := strings.CutPrefix(path, modulePath+"/internal/")
	if !ok {
		return false
	}
	switch rel {
	case "runtime/engine", "runtime/quiet", "runtime/internal/heap", "runtime/value", "runtime/collection", "builtin", "builtin/intl",
		"bytecode", "wtf8", "xstrings", "waiterlist", "srcpos",
		"parser", "compiler", "regexp",
		"json", "temporal", "datetime", "modulegraph":
		return true
	}
	return strings.HasPrefix(rel, "intl/")
}

// TestBoundedBulkStdlibCalls checks that JS-input-facing runtime packages do not call unbounded
// O(N) stdlib functions or pre-allocating Grow methods directly without an audited bound.
func TestBoundedBulkStdlibCalls(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {

		flaggedFuncs := map[string]map[string]bool{
			"strings": {
				"IndexByte": true, "Index": true, "IndexAny": true, "LastIndex": true, "LastIndexByte": true,
				"Contains": true, "ContainsAny": true, "ContainsRune": true, "Count": true,
				"ToLower": true, "ToUpper": true, "ToValidUTF8": true,
				"Repeat": true, "ReplaceAll": true, "Split": true, "Join": true, "Clone": true, "Map": true,
				"Trim": true, "TrimSpace": true, "TrimLeft": true, "TrimRight": true,
			},
			"bytes": {
				"IndexByte": true, "Index": true, "Count": true, "Repeat": true,
				"ToLower": true, "ToUpper": true, "Equal": true, "Compare": true, "Clone": true,
			},
			"unicode/utf8": {
				"RuneCount": true, "RuneCountInString": true, "Valid": true, "ValidString": true,
			},
			"slices": {
				"Clone": true, "Grow": true, "Reverse": true, "Sort": true, "SortFunc": true, "SortStableFunc": true,
				"Equal": true, "Compare": true, "Contains": true,
			},
			"maps": {
				"Copy": true, "Clone": true,
			},
			"hash/maphash": {
				"String": true, "Bytes": true,
			},
		}
		flaggedMethods := map[string]map[string]bool{
			"strings.Builder": {"Grow": true},
			"bytes.Buffer":    {"Grow": true},
			"math/big.Int": {
				"Lsh": true, "Rsh": true, "Mul": true, "Quo": true, "Rem": true, "QuoRem": true,
				"Div": true, "Mod": true, "Exp": true, "And": true, "Or": true, "Xor": true, "AndNot": true,
				"Text": true, "SetString": true,
			},
		}

		allowlist := maps.Clone(boundedBulkStdlibAllowlist)
		if prog.goos == "js" {
			maps.Copy(allowlist, boundedBulkStdlibAllowlistJS)
		} else {
			maps.Copy(allowlist, boundedBulkStdlibAllowlistNotJS)
		}

		usedAllow := map[string]bool{}
		for _, p := range prog.pkgs {
			if !isBulkStdlibTargetPkg(p.path) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					owner := shortOwner(&p, fn)
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						var id *ast.Ident
						switch fun := ast.Unparen(call.Fun).(type) {
						case *ast.Ident:
							id = fun
						case *ast.SelectorExpr:
							id = fun.Sel
						case *ast.IndexExpr:
							if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
								id = sel.Sel
							}
						case *ast.IndexListExpr:
							if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
								id = sel.Sel
							}
						}
						if id == nil {
							return true
						}
						fobj, ok := used(p.info.Uses[id]).(*types.Func)
						if !ok || fobj.Pkg() == nil {
							return true
						}
						pkgPath := fobj.Pkg().Path()
						var matched string
						if recv := fobj.Signature().Recv(); recv != nil {
							if nt := namedType(recv.Type()); nt != nil {
								typeKey := pkgPath + "." + nt.Obj().Name()
								if flaggedMethods[typeKey][fobj.Name()] {
									matched = "(*" + typeKey + ")." + fobj.Name()
								}
							}
						} else if flaggedFuncs[pkgPath][fobj.Name()] {
							matched = pkgPath + "." + fobj.Name()
						}
						if matched == "" {
							return true
						}
						if allowlist[owner] != "" {
							usedAllow[owner] = true
						} else {
							t.Errorf("%v: %s calls bulk stdlib %s without allowlist", p.fset.Position(call.Pos()), owner, matched)
						}
						return true
					})
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(allowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no boundedBulkStdlibAllowlist entry", name)
			}
		}
	})
}

// wtf8StringConversionAllowlist lists non-test functions outside internal/wtf8 whose dynamic
// wtf8.String(...) conversions have been audited to produce canonical WTF-8.
var wtf8StringConversionAllowlist = map[string]string{
	// internal/numconv
	"numconv.FormatBigInt":          "ASCII radix digits",
	"numconv.formatPow2Digits":      "ASCII radix digits",
	"numconv.NumberToString":        "ASCII number formatting",
	"numconv.NumberToRadixString":   "ASCII radix number formatting",
	"numconv.formatPow2Radix":       "ASCII radix number formatting",
	"numconv.formatSmallRadix":      "ASCII radix number formatting",
	"numconv.ParseValidatedDecimal": "validated ASCII decimal string",

	// internal/shortstrings
	"shortstrings.Builder.WriteRune": "single code point from wtf8.AppendRune",
	"shortstrings.String":            "packed canonical WTF-8 short string bytes",

	// internal/srcpos
	"srcpos.Table.SourceLine": "line trimmed of line terminators from canonical WTF-8 source",

	// internal/modulegraph
	"modulegraph.Node.Exports": "module export names from validated UTF-8/WTF-8 AST",

	// internal/parser
	"parser.ParseFunction":                "ASCII wrapper concatenated with canonical WTF-8 params/body",
	"parser.appendSourceByte":             "canonical WTF-8 source slice at code-point boundary",
	"parser.parser.fail":                  "parser source converted from canonical WTF-8 input",
	"parser.parser.parseClassMember":      "validated JS identifier UTF-8",
	"parser.parser.parseImportAttributes": "canonical WTF-8 attribute key from lexer",
	"parser.parser.parsePrimary":          "canonical WTF-8 regexp pattern and flags from lexer",
	"parser.parser.parseStringLit":        "canonical WTF-8 string literal from lexer",
	"parser.parser.parseTemplate":         "canonical WTF-8 template cooked/raw text from lexer",
	"parser.parser.scanEscape":            "canonical WTF-8 source slice at code-point boundary",

	// internal/compiler
	"compiler.compiler.compileEval":         "validated JS identifier UTF-8",
	"compiler.compiler.compileFunction":     "validated JS identifier UTF-8",
	"compiler.compiler.compileModule":       "validated JS identifier UTF-8",
	"compiler.compiler.compileScript":       "validated JS identifier UTF-8",
	"compiler.compiler.detachFuncStrings":   "validated JS identifier UTF-8",
	"compiler.compiler.detachModuleStrings": "validated JS identifier UTF-8",
	"compiler.fn.assign":                    "validated JS identifier UTF-8",
	"compiler.fn.assignmentScope":           "validated JS identifier UTF-8",
	"compiler.fn.callReference":             "validated JS identifier UTF-8",
	"compiler.fn.callSingle":                "validated JS identifier UTF-8",
	"compiler.fn.checkGlobalVars":           "validated JS identifier UTF-8",
	"compiler.fn.checkTDZ":                  "validated JS identifier UTF-8",
	"compiler.fn.class":                     "validated JS identifier / private name UTF-8",
	"compiler.fn.declareAnnexBGlobal":       "validated JS identifier UTF-8",
	"compiler.fn.declareLexical":            "validated JS identifier UTF-8",
	"compiler.fn.decoratedMembers":          "validated JS private name UTF-8",
	"compiler.fn.delete":                    "validated JS identifier UTF-8",
	"compiler.fn.destructure":               "validated JS identifier UTF-8",
	"compiler.fn.exprInto":                  "validated JS identifier UTF-8",
	"compiler.fn.fieldInit":                 "validated JS private name UTF-8",
	"compiler.fn.hoistLoopUpvals":           "validated JS identifier UTF-8",
	"compiler.fn.loadStatic":                "validated JS identifier UTF-8",
	"compiler.fn.loadVarFrom":               "validated JS identifier UTF-8",
	"compiler.fn.loadTarget":                "validated JS identifier UTF-8",
	"compiler.fn.memberSingle":              "validated JS identifier UTF-8",
	"compiler.fn.memberStep":                "validated JS identifier UTF-8",
	"compiler.fn.method":                    "validated JS private name UTF-8",
	"compiler.fn.methodProperty":            "validated JS identifier UTF-8",
	"compiler.fn.methodReference":           "validated JS identifier UTF-8",
	"compiler.fn.propertyKey":               "validated JS identifier UTF-8",
	"compiler.fn.resolveName":               "validated JS identifier UTF-8",
	"compiler.fn.setAnnexBGlobal":           "validated JS identifier UTF-8",
	"compiler.fn.stmt":                      "validated JS identifier UTF-8",
	"compiler.fn.storeElement":              "validated JS identifier UTF-8",
	"compiler.fn.storeEvalVar":              "validated JS identifier UTF-8",
	"compiler.fn.storeStatic":               "validated JS identifier UTF-8",
	"compiler.fn.storeTarget":               "validated JS identifier UTF-8",
	"compiler.fn.storeVarTo":                "validated JS identifier UTF-8",
	"compiler.fn.targetBefore":              "validated JS identifier UTF-8",
	"compiler.fn.update":                    "validated JS identifier UTF-8",
	"compiler.fn.varDecl":                   "validated JS identifier UTF-8",
	"compiler.keyName":                      "validated JS identifier UTF-8",

	// internal/regexp
	"regexp.compiler.analyze":           "single code point from wtf8.AppendRune",
	"regexp.compiler.analyzeFoldPrefix": "ASCII case-folded literal bytes",
	"regexp.compiler.analyzeNeed":       "non-surrogate scalar run encoded via wtf8.AppendRune",
	"regexp.compiler.literalRun":        "surrogate-pair-merged literal run via wtf8.AppendRune",

	// internal/runtime/internal/heap
	"runtime/internal/heap.DequeBuf.stringValue":              "canonical WTF-8 deque buffer contents",
	"runtime/internal/heap.ObjectExtendExclusive":             "canonical WTF-8 exclusive string builder contents",
	"runtime/internal/heap.ObjectExtendExclusiveJoined":       "canonical WTF-8 exclusive string builder contents",
	"runtime/internal/heap.Object.setBufText":                 "canonical WTF-8 backing buffer",
	"runtime/internal/heap.Object.setDequeText":               "canonical WTF-8 deque backing buffer",
	"runtime/internal/heap.RealmExtendTailASCII":              "ASCII string builder contents",
	"runtime/internal/heap.RealmHasOwnPropertyPlain":          "packed canonical WTF-8 short string bytes",
	"runtime/internal/heap.RealmIndexName":                    "ASCII uint32 index digits",
	"runtime/internal/heap.RealmPart.NewASCIIStringBytes":     "validated ASCII bytes",
	"runtime/internal/heap.RealmNewConcatenatedBuilderString": "canonical WTF-8 concatenated builder contents",
	"runtime/internal/heap.RealmPart.NewStringBuilder":        "canonical WTF-8 string builder contents",
	"runtime/internal/heap.RealmPart.NewStringBytes":          "canonical WTF-8 byte slice",
	"runtime/internal/heap.RealmPart.UnitString":              "single code unit from wtf8.AppendRune",
	"runtime/internal/heap.RealmPart.concatASCIIParts":        "concatenated ASCII string parts",
	"runtime/internal/heap.RealmPart.newInlineASCIIString":    "validated ASCII string bytes",
	"runtime/internal/heap.SpaceIndexKey":                     "ASCII uint32 index digits",
	"runtime/internal/heap.SpaceInternIndexString":            "ASCII uint32 index digits",
	"runtime/internal/heap.SpaceShortQueryKey":                "packed canonical WTF-8 short string bytes",
	"runtime/internal/heap.Value.shortStringIndex":            "packed canonical WTF-8 short string bytes",
	"runtime/internal/heap.formatStack":                       "canonical WTF-8 stack frames separated by ASCII",

	// internal/runtime/quiet
	"runtime/quiet.DateToStringKernel": "ASCII check on date formatting buffer",

	// internal/runtime/engine
	"runtime/engine.ExecutionContext.BigIntToString":         "ASCII radix digits from strconv.FormatInt",
	"runtime/engine.ExecutionContext.ConcatStrings":          "canonical WTF-8 short concat buffer",
	"runtime/engine.ExecutionContext.RegExpFlagsString":      "ASCII regexp flags string",
	"runtime/engine.ExecutionContext.ToWellFormed":           "valid UTF-8 from wtf8.ToValidUTF8",
	"runtime/engine.ExecutionContext.concat":                 "canonical WTF-8 short concat buffer",
	"runtime/engine.ExecutionContext.concatASCIIBytesString": "canonical WTF-8 short concat buffer",
	"runtime/engine.ExecutionContext.concatStringASCIIBytes": "canonical WTF-8 short concat buffer",
	"runtime/internal/heap.RealmExtendTailString":            "canonical WTF-8 string builder contents",
	"runtime/engine.ExecutionContext.memoizedConcat":         "canonical WTF-8 memoized concat buffer",
	"runtime/engine.ExecutionContext.newIndexString":         "ASCII uint32 index digits",
	"runtime/engine.Module.newNamespace":                     "validated module export name UTF-8",
	"runtime/internal/heap.RealmNewTailString":               "canonical WTF-8 string builder contents",
	"runtime/engine.ExecutionContext.padShort":               "single surrogate from wtf8.AppendRune",
	"runtime/engine.nativeFunctionSourceName":                "ASCII prefix stripped from canonical WTF-8 function name",
	"runtime/engine.agent.KeyString":                         "ASCII uint32 index digits",

	// internal/json
	"json.Stringifier.stringify": "ASCII space repetition",
	"json.writer.appendString":   "canonical WTF-8 bytes from Value.AppendStringBytes",

	// internal/temporal
	"temporal.CanonicalizeCalendar": "valid UTF-8 calendar identifier from caller",

	// internal/intl/...
	"intl/duration.Formatter.listParts": "valid UTF-8 formatted duration part",
	"intl/list.appendLiteral":           "valid UTF-8 CLDR list literal",
	"intl/list.appendNestedPieces":      "valid UTF-8 CLDR list literal",
	"intl/list.deconstruct":             "valid UTF-8 CLDR list literal",
	"intl/number.Parse":                 "valid UTF-8 string from ToValidUTF8Poll or numeric formatter",
	"intl/number.roundedToNumber":       "validated ASCII numeric string",

	// internal/builtin
	"builtin.calendarField":              "valid UTF-8 calendar/era/monthCode identifier",
	"builtin.dateToISOString":            "ASCII ISO 8601 date string",
	"builtin.durationToJSONNative":       "ASCII ISO 8601 duration string",
	"builtin.durationToString":           "ASCII ISO 8601 duration string",
	"builtin.escapeRegExpPattern":        "canonical WTF-8 pattern with ASCII escapes",
	"builtin.get":                        "ASCII Temporal option property name",
	"builtin.getRelativeToOption":        "validated UTF-8 Temporal time zone annotation",
	"builtin.init":                       "ASCII legacy RegExp $1..$9 static property names",
	"builtin.initError":                  "ASCII built-in Error constructor names",
	"builtin.initMathProperties":         "ASCII Math constant names",
	"builtin.initRegExp":                 "ASCII RegExp flag property names",
	"builtin.initSymbol":                 "ASCII well-known Symbol names",
	"builtin.initTypedArrays":            "ASCII TypedArray constructor names",
	"builtin.instantToJSONNative":        "ASCII ISO 8601 instant string",
	"builtin.instantToString":            "ASCII ISO 8601 instant string",
	"builtin.parseCalendarString":        "valid UTF-8 from requireString (ToValidUTF8Poll)",
	"builtin.plainDateTimeToJSONNative":  "ASCII ISO 8601 date-time string",
	"builtin.plainDateTimeToString":      "ASCII ISO 8601 date-time string",
	"builtin.plainDateToJSONNative":      "ASCII ISO 8601 date string",
	"builtin.plainDateToString":          "ASCII ISO 8601 date string",
	"builtin.plainMonthDayToJSONNative":  "ASCII ISO 8601 month-day string",
	"builtin.plainMonthDayToString":      "ASCII ISO 8601 month-day string",
	"builtin.plainTimeToJSONNative":      "ASCII ISO 8601 time string",
	"builtin.plainTimeToString":          "ASCII ISO 8601 time string",
	"builtin.plainYearMonthToJSONNative": "ASCII ISO 8601 year-month string",
	"builtin.plainYearMonthToString":     "ASCII ISO 8601 year-month string",
	"builtin.regExpEscape":               "canonical WTF-8 input with ASCII escapes",
	"builtin.repeatString":               "non-pair-joining repetition of canonical WTF-8 string",
	"builtin.roundToOptions":             "ASCII Temporal option property name",
	"builtin.stringOption":               "ASCII option property name",
	"builtin.temporalNowTimeZoneId":      "valid UTF-8 IANA/offset time zone identifier",
	"builtin.toTemporalZonedDateTime":    "validated UTF-8 Temporal time zone annotation",
	"builtin.typedArrayToStringTag":      "ASCII TypedArray name",
	"builtin.zonedDateTimeOffset":        "ASCII UTC offset string",
	"builtin.zonedDateTimeTimeZoneId":    "valid UTF-8 IANA/offset time zone identifier",
	"builtin.zonedDateTimeToJSONNative":  "ASCII ISO 8601 zoned date-time string",
	"builtin.zonedDateTimeToString":      "ASCII ISO 8601 zoned date-time string",

	// internal/builtin/intl
	"builtin/intl.newLocaleData":                      "ASCII keyword values from a canonical locale tag",
	"builtin/intl.InitStringLocale":                   "ASCII built-in method names",
	"builtin/intl.canonicalizeLocaleList":             "valid UTF-8 from wtf8.ToValidUTF8",
	"builtin/intl.collatorResolvedOptions":            "ASCII option names and valid UTF-8 resolved values",
	"builtin/intl.createDateTimeFormat":               "valid UTF-8 from getOption (ToValidUTF8Poll)",
	"builtin/intl.createNumberFormat":                 "valid UTF-8 from getOption/ToValidUTF8Poll",
	"builtin/intl.dateTimeFormatData.resolvedOptions": "ASCII option names and valid UTF-8 resolved values",
	"builtin/intl.displayNamesData.of":                "valid UTF-8 from wtf8.ToValidUTF8",
	"builtin/intl.durationFormatFormat":               "valid UTF-8 CLDR formatted duration",
	"builtin/intl.durationToLocaleString":             "valid UTF-8 CLDR formatted duration",
	"builtin/intl.formattedString":                    "valid UTF-8 CLDR formatted number",
	"builtin/intl.getNumberOption":                    "ASCII option property name",
	"builtin/intl.getOption":                          "ASCII option name and valid UTF-8 from ToValidUTF8Poll",
	"builtin/intl.getOptionValue":                     "ASCII option property name",
	"builtin/intl.getter":                             "ASCII accessor property name",
	"builtin/intl.method":                             "ASCII method property name",
	"builtin/intl.newLocale":                          "valid UTF-8 from getOption/ToValidUTF8Poll",
	"builtin/intl.newString":                          "valid UTF-8 CLDR/locale string",
	"builtin/intl.numberFormatData.resolvedOptions":   "ASCII option names and valid UTF-8 resolved values",
	"builtin/intl.partsArray":                         "valid UTF-8 CLDR formatted number part",
	"builtin/intl.pluralRulesResolvedOptions":         "ASCII option names and valid UTF-8 resolved values",
	"builtin/intl.pluralRulesSelect":                  "ASCII CLDR plural category",
	"builtin/intl.pluralRulesSelectRange":             "ASCII CLDR plural category",
	"builtin/intl.relativeTimeFormatData.partition":   "valid UTF-8 from wtf8.ToValidUTF8",
	"builtin/intl.resolvedOptions":                    "ASCII option names and valid UTF-8 resolved values",
	"builtin/intl.segmenterResolvedOptions":           "valid UTF-8 resolved locale and ASCII granularity",
	"builtin/intl.subtagOption":                       "valid UTF-8 from getOption (ToValidUTF8Poll)",
	"builtin/intl.toDurationRecord":                   "ASCII duration unit property names",
	"builtin/intl.typeOption":                         "valid UTF-8 from getOption (ToValidUTF8Poll)",
	"builtin/intl.unitPartsArray":                     "valid UTF-8 CLDR formatted relative time part",
}

// TestWTF8StringConversions checks that dynamic wtf8.String(...) conversions outside
// internal/wtf8 either use safe wtf8 constructors or are explicitly allowlisted with an
// invariant justification. Compile-time constant strings that are valid UTF-8 are always allowed.
func TestWTF8StringConversions(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var wtf8StringObj types.Object
		for _, p := range prog.pkgs {
			if p.path == modulePath+"/internal/wtf8" {
				wtf8StringObj = p.pkg.Scope().Lookup("String")
				break
			}
		}
		if wtf8StringObj == nil {
			t.Fatal("wtf8.String not found")
		}

		usedAllow := map[string]bool{}
		inspect := func(p *checkedPackage, node ast.Node, owner string) {
			ast.Inspect(node, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != 1 || !p.info.Types[call.Fun].IsType() {
					return true
				}
				dst, ok := types.Unalias(p.info.TypeOf(call.Fun)).(*types.Named)
				if !ok || dst.Obj() != wtf8StringObj {
					return true
				}
				arg := call.Args[0]
				if tv, ok := p.info.Types[arg]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
					if utf8.ValidString(constant.StringVal(tv.Value)) {
						return true
					}
				}
				if src, ok := types.Unalias(p.info.TypeOf(arg)).(*types.Named); ok && src.Obj() == wtf8StringObj {
					return true
				}
				if wtf8StringConversionAllowlist[owner] != "" {
					usedAllow[owner] = true
				} else {
					t.Errorf("%v: %s converts %s directly to wtf8.String; use wtf8.FromValidUTF8/Buffer/Builder or audit and allowlist",
						p.fset.Position(call.Pos()), owner, p.info.TypeOf(arg))
				}
				return true
			})
		}

		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) || p.path == modulePath+"/internal/wtf8" {
				continue
			}
			pkgOwner := "ekuma.init"
			if p.path != modulePath {
				pkgOwner = strings.TrimPrefix(strings.TrimPrefix(p.path, modulePath+"/"), "internal/") + ".init"
			}
			for _, file := range p.files {
				for _, decl := range file.Decls {
					switch d := decl.(type) {
					case *ast.GenDecl:
						for _, spec := range d.Specs {
							vs, ok := spec.(*ast.ValueSpec)
							if !ok {
								continue
							}
							for _, val := range vs.Values {
								inspect(&p, val, pkgOwner)
							}
						}
					case *ast.FuncDecl:
						if d.Body == nil {
							continue
						}
						inspect(&p, d.Body, shortOwner(&p, d))
					}
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(wtf8StringConversionAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no wtf8StringConversionAllowlist entry", name)
			}
		}
	})
}

// unboundedFormatterAllowlist lists non-test functions in internal/builtin/... that
// intentionally call an unbounded formatter or normalizer twin on provably bounded inputs.
var unboundedFormatterAllowlist = map[string]string{
	"builtin/intl.greekUpper":                       "normalizes a single UTF-8 rune (<= 4 bytes)",
	"builtin/intl.relativeTimeFormatData.partition": "formats a finite float64 with default 3 fraction digits",
}

// TestLimitedFormattersAndNormalizers checks that non-test code in internal/builtin/...
// calls *Limited formatter/normalizer variants rather than their unbounded twins unless
// explicitly allowlisted with a documented input bound.
func TestLimitedFormattersAndNormalizers(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		pkgByPath := map[string]*checkedPackage{}
		for i := range prog.pkgs {
			pkgByPath[prog.pkgs[i].path] = &prog.pkgs[i]
		}

		lookupFunc := func(relPkg, name string) types.Object {
			p := pkgByPath[modulePath+"/"+relPkg]
			if p == nil {
				t.Fatalf("package %s not found", relPkg)
			}
			obj := p.pkg.Scope().Lookup(name)
			if obj == nil {
				t.Fatalf("%s.%s not found", relPkg, name)
			}
			return used(obj)
		}
		lookupMethod := func(relPkg, typeName, methodName string) types.Object {
			p := pkgByPath[modulePath+"/"+relPkg]
			if p == nil {
				t.Fatalf("package %s not found", relPkg)
			}
			tn, ok := p.pkg.Scope().Lookup(typeName).(*types.TypeName)
			if !ok {
				t.Fatalf("%s.%s type not found", relPkg, typeName)
			}
			obj, _, _ := types.LookupFieldOrMethod(types.NewPointer(tn.Type()), true, p.pkg, methodName)
			if obj == nil {
				t.Fatalf("(*%s.%s).%s not found", relPkg, typeName, methodName)
			}
			return used(obj)
		}

		unboundedTargets := map[types.Object]string{
			lookupFunc("internal/unorm", "String"):                                 "unorm.String",
			lookupFunc("internal/wtf8", "MapWellFormed"):                           "wtf8.MapWellFormed",
			lookupMethod("internal/intl/number", "Formatter", "Format"):            "(*number.Formatter).Format",
			lookupMethod("internal/intl/number", "Formatter", "FormatWithOptions"): "(*number.Formatter).FormatWithOptions",
			lookupMethod("internal/intl/list", "Formatter", "Format"):              "(*list.Formatter).Format",
		}

		usedAllow := map[string]bool{}
		inspect := func(p *checkedPackage, node ast.Node, owner string) {
			ast.Inspect(node, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				var obj types.Object
				switch fun := ast.Unparen(call.Fun).(type) {
				case *ast.Ident:
					obj = p.info.Uses[fun]
				case *ast.SelectorExpr:
					obj = p.info.Uses[fun.Sel]
				}
				what := unboundedTargets[used(obj)]
				if what == "" {
					return true
				}
				if unboundedFormatterAllowlist[owner] != "" {
					usedAllow[owner] = true
				} else {
					t.Errorf("%v: %s calls unbounded %s; use the *Limited variant or allowlist with a documented input bound",
						p.fset.Position(call.Pos()), owner, what)
				}
				return true
			})
		}

		for _, p := range prog.pkgs {
			if p.path != modulePath+"/internal/builtin" && !strings.HasPrefix(p.path, modulePath+"/internal/builtin/") {
				continue
			}
			pkgOwner := strings.TrimPrefix(p.path, modulePath+"/internal/") + ".init"
			for _, file := range p.files {
				for _, decl := range file.Decls {
					switch d := decl.(type) {
					case *ast.GenDecl:
						for _, spec := range d.Specs {
							vs, ok := spec.(*ast.ValueSpec)
							if !ok {
								continue
							}
							for _, val := range vs.Values {
								inspect(&p, val, pkgOwner)
							}
						}
					case *ast.FuncDecl:
						if d.Body == nil {
							continue
						}
						inspect(&p, d.Body, shortOwner(&p, d))
					}
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(unboundedFormatterAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no unboundedFormatterAllowlist entry", name)
			}
		}
	})
}

// ownedStringAllowlist lists non-test functions that intentionally call
// RealmPart.NewOwnedString or RealmPart.newOwnedASCIIString directly on an exact-sized
// backing allocation.
var ownedStringAllowlist = map[string]string{
	"runtime/internal/heap.RealmNewBufferString":          "wtf8.Buffer.String allocates an exact-sized copy",
	"runtime/internal/heap.RealmPart.NewBuilderString":    "wtf8.Clone allocates an exact-sized detached copy",
	"runtime/internal/heap.RealmPart.NewASCIIStringBytes": "string([]byte) allocates an exact-sized copy",
	"runtime/internal/heap.RealmPart.NewStringBytes":      "string([]byte) allocates an exact-sized copy",
	"runtime/internal/heap.RealmPart.SliceString":         "wtf8.Clone allocates an exact-sized detached copy",
	"runtime/internal/heap.RealmPart.substringASCII":      "wtf8.Clone allocates an exact-sized detached copy",
	"runtime/internal/heap.RealmPart.builtString":         "shortstrings.Builder.String allocates an exact-sized copy",
	"runtime/quiet.Context.LastMatchCapture":              "wtf8.Slice returns cloned=true only when it allocated a fresh exact-sized buffer",
	"json.Parser.parseText":                               "wtf8.Buffer.String from ScanString allocates an exact-sized copy",
	"builtin.stringRepeat":                                "repeatString allocates an exact-sized repeated string",
}

// builderStringToNewStringAllowlist lists non-test functions that intentionally pass a
// builder's .String() result to NewString / NewASCIIString after enforcing slack
// shrink-cloning and ownership marking.
var builderStringToNewStringAllowlist = map[string]string{
	"runtime/internal/heap.RealmPart.NewStringBuilder": "centralized strings.Builder finalizer with slack shrink-cloning and ownership marking",
}

func unwrapWTF8Conversion(p *checkedPackage, expr ast.Expr, wtf8StringObj types.Object) ast.Expr {
	for {
		expr = ast.Unparen(expr)
		call, ok := expr.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 || !p.info.Types[call.Fun].IsType() {
			return expr
		}
		dst, ok := types.Unalias(p.info.TypeOf(call.Fun)).(*types.Named)
		if !ok || dst.Obj() != wtf8StringObj {
			return expr
		}
		expr = call.Args[0]
	}
}

func builderStringCallKind(p *checkedPackage, expr ast.Expr, wtf8StringObj types.Object) (string, bool) {
	expr = unwrapWTF8Conversion(p, expr, wtf8StringObj)
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return "", false
	}
	var obj types.Object
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		obj = p.info.Uses[fun]
	case *ast.SelectorExpr:
		obj = p.info.Uses[fun.Sel]
	}
	fn, ok := used(obj).(*types.Func)
	if !ok || fn.Name() != "String" {
		return "", false
	}
	recv := fn.Signature().Recv()
	if recv == nil {
		return "", false
	}
	rt := recv.Type()
	if ptr, ok := types.Unalias(rt).(*types.Pointer); ok {
		rt = ptr.Elem()
	}
	named, ok := types.Unalias(rt).(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return "", false
	}
	pkgPath := named.Obj().Pkg().Path()
	typeName := named.Obj().Name()
	if pkgPath == "strings" && typeName == "Builder" {
		return "(*strings.Builder).String", true
	}
	if pkgPath == modulePath+"/internal/wtf8" && (typeName == "Builder" || typeName == "LimitedBuilder") {
		return "(*wtf8." + typeName + ").String", true
	}
	return "", false
}

// TestOwnedStringBoundary enforces two invariants across all non-test packages:
// 1. Direct calls to RealmPart.NewOwnedString and RealmPart.newOwnedASCIIString are confined
// to ownedStringAllowlist.
// 2. Builder .String() results are never passed directly (or via a local variable) to
// NewString / NewASCIIString / NewOwnedString / newOwnedASCIIString; callers must use
// NewBuilderString, NewStringBuilder, NewASCIIBuilderString, or NewConcatenatedBuilderString.
func TestOwnedStringBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		pkgByPath := map[string]*checkedPackage{}
		for i := range prog.pkgs {
			pkgByPath[prog.pkgs[i].path] = &prog.pkgs[i]
		}

		lookupFunc := func(relPkg, funcName string) types.Object {
			p := pkgByPath[modulePath+"/"+relPkg]
			if p == nil {
				t.Fatalf("package %s not found", relPkg)
			}
			obj := p.pkg.Scope().Lookup(funcName)
			if obj == nil {
				t.Fatalf("%s.%s not found", relPkg, funcName)
			}
			return used(obj)
		}

		lookupMethod := func(relPkg, typeName, methodName string, ptrRecv bool) types.Object {
			p := pkgByPath[modulePath+"/"+relPkg]
			if p == nil {
				t.Fatalf("package %s not found", relPkg)
			}
			tn, ok := p.pkg.Scope().Lookup(typeName).(*types.TypeName)
			if !ok {
				t.Fatalf("%s.%s type not found", relPkg, typeName)
			}
			tRecv := tn.Type()
			if ptrRecv {
				tRecv = types.NewPointer(tRecv)
			}
			obj, _, _ := types.LookupFieldOrMethod(tRecv, true, p.pkg, methodName)
			if obj == nil {
				t.Fatalf("(%s.%s).%s not found", relPkg, typeName, methodName)
			}
			return used(obj)
		}

		wtf8Pkg := pkgByPath[modulePath+"/internal/wtf8"]
		if wtf8Pkg == nil {
			t.Fatal("internal/wtf8 package not found")
		}
		wtf8StringObj := wtf8Pkg.pkg.Scope().Lookup("String")
		if wtf8StringObj == nil {
			t.Fatal("wtf8.String not found")
		}

		ownedTargets := map[types.Object]string{
			lookupMethod("internal/runtime/internal/heap", "RealmPart", "NewOwnedString", true):      "RealmPart.NewOwnedString",
			lookupMethod("internal/runtime/internal/heap", "RealmPart", "newOwnedASCIIString", true): "RealmPart.newOwnedASCIIString",
		}

		newStringTargets := map[types.Object]string{
			lookupMethod("internal/runtime/internal/heap", "RealmPart", "NewString", true):           "RealmPart.NewString",
			lookupFunc("internal/runtime/internal/heap", "RealmNewASCIIString"):                      "RealmNewASCIIString",
			lookupMethod("internal/runtime/internal/heap", "RealmPart", "NewOwnedString", true):      "RealmPart.NewOwnedString",
			lookupMethod("internal/runtime/internal/heap", "RealmPart", "newOwnedASCIIString", true): "RealmPart.newOwnedASCIIString",
			lookupMethod("internal/runtime/quiet", "Context", "newString", false):                    "runtime/quiet.Context.newString",
		}

		usedOwned := map[string]bool{}
		usedBuilderToNew := map[string]bool{}

		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					owner := shortOwner(&p, fn)

					// Collect local variables assigned from a builder .String() call (transitively).
					builderVars := map[*types.Var]string{}
					exprBuilderKind := func(expr ast.Expr) (string, bool) {
						if kind, ok := builderStringCallKind(&p, expr, wtf8StringObj); ok {
							return kind, true
						}
						if id, ok := unwrapWTF8Conversion(&p, expr, wtf8StringObj).(*ast.Ident); ok {
							if v, ok := p.info.Uses[id].(*types.Var); ok {
								if kind := builderVars[v]; kind != "" {
									return kind, true
								}
							}
						}
						return "", false
					}
					for {
						changed := false
						ast.Inspect(fn.Body, func(n ast.Node) bool {
							switch n := n.(type) {
							case *ast.AssignStmt:
								if len(n.Lhs) != len(n.Rhs) {
									return true
								}
								for i, rhs := range n.Rhs {
									kind, ok := exprBuilderKind(rhs)
									if !ok {
										continue
									}
									id, ok := ast.Unparen(n.Lhs[i]).(*ast.Ident)
									if !ok {
										continue
									}
									var v *types.Var
									if def, ok := p.info.Defs[id].(*types.Var); ok {
										v = def
									} else if use, ok := p.info.Uses[id].(*types.Var); ok {
										v = use
									}
									if v != nil && builderVars[v] == "" {
										builderVars[v] = kind
										changed = true
									}
								}
							case *ast.ValueSpec:
								if len(n.Names) != len(n.Values) {
									return true
								}
								for i, val := range n.Values {
									kind, ok := exprBuilderKind(val)
									if !ok {
										continue
									}
									if v, ok := p.info.Defs[n.Names[i]].(*types.Var); ok && builderVars[v] == "" {
										builderVars[v] = kind
										changed = true
									}
								}
							}
							return true
						})
						if !changed {
							break
						}
					}

					ast.Inspect(fn.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						var obj types.Object
						switch fun := ast.Unparen(call.Fun).(type) {
						case *ast.Ident:
							obj = p.info.Uses[fun]
						case *ast.SelectorExpr:
							obj = p.info.Uses[fun.Sel]
						}
						callee := used(obj)
						if what := ownedTargets[callee]; what != "" {
							if ownedStringAllowlist[owner] != "" {
								usedOwned[owner] = true
							} else {
								t.Errorf("%v: %s calls %s directly; use NewBufferString, NewBuilderString, NewStringBuilder, NewASCIIBuilderString, or allowlist",
									p.fset.Position(call.Pos()), owner, what)
							}
						}
						if target := newStringTargets[callee]; target != "" && len(call.Args) == 1 {
							if kind, ok := exprBuilderKind(call.Args[0]); ok {
								if builderStringToNewStringAllowlist[owner] != "" {
									usedBuilderToNew[owner] = true
								} else {
									t.Errorf("%v: %s passes %s to %s; use NewBuilderString, NewStringBuilder, NewASCIIBuilderString, or NewConcatenatedBuilderString",
										p.fset.Position(call.Pos()), owner, kind, target)
								}
							}
						}
						return true
					})
				}
			}
		}

		for _, name := range slices.Sorted(maps.Keys(ownedStringAllowlist)) {
			if !usedOwned[name] {
				t.Errorf("%s needs no ownedStringAllowlist entry", name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(builderStringToNewStringAllowlist)) {
			if !usedBuilderToNew[name] {
				t.Errorf("%s needs no builderStringToNewStringAllowlist entry", name)
			}
		}
	})
}

// dynamicValueSliceAllowlist lists non-test functions outside internal/runtime/internal/heap whose dynamic
// make([]value.Value, ...) calls have been audited for MaxValueSliceLen and upfront-alloc caps.
var dynamicValueSliceAllowlist = map[string]string{
	"ekuma.VM.objectOfUnpolled":                        "context-free ValueOf bounded by maxValueElements",
	"ekuma.VM.objectOf":                                "bounded by maxValueElements",
	"ekuma.VM.mapProperties":                           "bounded by maxValueElements",
	"runtime/collection.Table.Keys":                    "bounded by collection.MaxEntries",
	"runtime/engine.ExecutionContext.TakeValueScratch": "scratch pool bounded by caller <= MaxValueSliceLen",
	"runtime/engine.newGenerator":                      "bounded by bytecode register count (fp.Nregs()+1 <= 65536; enforced by compiler maxRegs = 65535)",
	"runtime/engine.agent.growStack":                   "VM value stack growth bounded by ag.maxStackSlots (defaultMaxStackSlots = 1<<25 on !wasm, 1<<23 on wasm) and polls before large allocations",
	"runtime/engine.agent.releaseStack":                "VM value stack shrink bounded by ag.sp+stackHeadroom <= maxIdleStack",
	"runtime/engine.agent.trySimpleNewWrapper":         "simple-new wrapper bounded by MaxInlineObjectValues",
	"runtime/engine.ExecutionContext.linkFunc":         "template literal cooked/raw slices bounded by parser AST",
	"runtime/engine.ExecutionContext.indexString":      "bounded by indexStringCount (1024)",
	"builtin/intl.localeGetWeekInfo":                   "bounded by <= 7 weekday entries",
}

// bulkBuiltinAllowlist lists non-test functions in JS-input-facing runtime packages whose direct
// copy(...) or clear(...) calls outside chunked loops/fixed arrays have been audited.
var bulkBuiltinAllowlist = map[string]string{
	// ekuma
	"ekuma.CopyBytesToGo":     "context-free Go host API without poller",
	"ekuma.CopyBytesToJS":     "context-free Go host API without poller",
	"ekuma.VM.leaveContainer": "defer cleanup; vm.valuePath bounded by container nesting depth",
	"ekuma.VM.dropArgs":       "defer cleanup on host function return/unwind",
	"ekuma.VM.withArgs":       "defer cleanup on Go-to-JS call return/unwind",

	// internal/numconv
	"numconv.quoRemAbs":       "copies at most one divisor-width word chunk per polled division iteration",
	"numconv.appendHalfUp":    "shifts IEEE-754 float64 decimal digits (<= ~420 bytes)",
	"numconv.precisionFixed":  "rewrites toPrecision float64 digits (p <= 100, -6 <= e < p, <= ~110 bytes)",
	"numconv.formatPow2Radix": "copies from stack-allocated [64]byte mantissa digits (<= 64 bytes)",

	// internal/regexp
	"regexp.Matcher.growStack": "bounded by m.maxStack (defaultMaxStack = 2<<20 frames)",
	"regexp.Matcher.repEnd":    "bounded by m.maxStack (defaultMaxStack = 2<<20 frames) after polled backward scan",

	// internal/runtime/internal/heap
	"runtime/internal/heap.ArrayBuilder.appendSlow":    "guarded by n < PollChunk and n < MaxPresizedElems",
	"runtime/internal/heap.RealmPrependElements":       "guarded by n <= PollChunk && k <= PollChunk",
	"runtime/internal/heap.Object.removeFirstElement":  "guarded by n < shiftCopyElems",
	"runtime/internal/heap.RealmCopyElementsSpliced":   "guarded by newLen <= MaxInlineObjectValues",
	"runtime/internal/heap.splicePacked":               "else branch guarded by len(tail) <= PollChunk",
	"runtime/internal/heap.RealmPart.spliceBoxed":      "else branch guarded by n-start-del <= PollChunk and k <= PollChunk",
	"runtime/internal/heap.RealmNewArrayCopyOfLength":  "called only with n <= MaxInlineObjectValues (16)",
	"runtime/internal/heap.Poller.CopyBufferBytes":     "guarded by n <= PollChunk or chunked loop at PollChunk with p.Poll()",
	"runtime/internal/heap.readBytes":                  "private chunk helper called only from CopyBufferBytes with len(dst) <= PollChunk",
	"runtime/internal/heap.copyWithOneShared":          "private chunk helper called only from CopyBufferBytes with n <= PollChunk",
	"runtime/internal/heap.writeBytes":                 "private chunk helper called only from CopyBufferBytes with len(src) <= PollChunk",
	"runtime/internal/heap.copyWithin":                 "private chunk helper called only from CopyBufferBytes with n <= PollChunk",
	"runtime/internal/heap.NewBigIntFromWords":         "copies inline BigInt magnitude of at most BigIntInlineWords+1 words",
	"runtime/internal/heap.ValueAccumulateBigInt":      "copies inline BigInt magnitude of at most BigIntInlineWords+1 words",
	"runtime/internal/heap.StringBuf.growDouble":       "called only when cap(b.buf) < maxDoubleCap (1<<20 == PollChunk)",
	"runtime/internal/heap.PropCache.RememberRead":     "clears fixed-size inline cache map (len < 64)",
	"runtime/internal/heap.NewObjectLit":               "copies at most maxInstanceSlots (16) slots",
	"runtime/internal/heap.copyString":                 "polled bulk copy helper itself; final copy has len <= PollChunk",
	"runtime/internal/heap.copySliceWithin":            "small overlapping copy bounded by poll.ChunkFor",
	"runtime/internal/heap.copySliceWithinSlow":        "overlapping copy in polled chunks",
	"runtime/internal/heap.ObjectTakeDataProperties":   "guarded by ne <= PollChunk and non-private shared shape count (<= PrivateShapeThreshold)",
	"runtime/internal/heap.RealmCloneOrdinaryObject":   "guarded by ne <= PollChunk and non-private shared shape count (<= PrivateShapeThreshold)",
	"runtime/internal/heap.RealmPlainEnumerableOwn":    "non-private shared shape count (<= PrivateShapeThreshold)",
	"runtime/internal/heap.Shape.AppendEnumerableKeys": "called only on shared shapes (<= PrivateShapeThreshold or fixed built-ins)",
	"runtime/internal/heap.SortUint32":                 "clears fixed 1<<16 radix histogram slice",
	"runtime/internal/heap.Object.leaveElems":          "pinnedElems is set only on bounded inline/combined storage (<= PollChunk)",
	"runtime/internal/heap.Object.removeSlot":          "called only when deleting from non-private shared shapes (<= PrivateShapeThreshold)",
	"runtime/internal/heap.appendValueSlow":            "AppendValue slow growth bounded by maxDenseValueSliceLen without poller parameter",
	"runtime/internal/heap.Truncated":                  "generic slice tail-zeroing helper used across bounded callers",
	"runtime/internal/heap.Object.leaveSlots":          "reachable from context-free VM.ValueOf; clears detached slot storage",
	"runtime/internal/heap.Object.appendNum":           "guarded by n < PollChunk; larger growths use appendPolled and shared copies use Copy",

	// internal/runtime/collection
	"runtime/collection.Table.resizeSmall":   "bounded by blockSize (128)",
	"runtime/collection.Table.resizeStorage": "block pointer slice bounded by maxEntries/blockSize (1<<17 << PollChunk); small bounded by blockSize (128)",
	"runtime/collection.Table.trimBlocks":    "block pointer slice bounded by maxEntries/blockSize (1<<17 << PollChunk)",

	// internal/compiler
	"compiler.copyScratch.trim": "defer scratch cleanup in putScratch; slices guarded by cap <= maxFreeCode / maxFreeCands",
	"compiler.trimChunks":       "defer scratch cleanup in putScratch; chunk pointer slice has len <= maxFreeChunks",
	"compiler.scratch.trim":     "defer scratch cleanup in putScratch; s.syms guarded by keepMaps and s.fns bounded by function nesting",
	"compiler.trimBufs":         "defer scratch cleanup in putScratch; buffer list bounded by function nesting depth",
	"compiler.fn.promoteCands":  "defer cleanup clearing s.runs on unwind",
	"compiler.fn.finish":        "map clears guarded by keepMaps(n, f.mapsPeak)",

	// internal/parser
	"parser.kept":       "guarded by cap(list) <= maxFreeList",
	"parser.keptHigh":   "guarded by cap(list) <= limit and clears only up to high-water mark",
	"parser.keptScopes": "scope pool bounded by parser nesting depth",

	// internal/runtime/engine
	"runtime/engine.ExecutionContext.PutValueScratch":     "guarded by cap(buf) <= maxValueScratchCap",
	"runtime/engine.ExecutionContext.TransferArrayBuffer": "chunked loop at value.PollChunk with cx.Poll()",
	"runtime/engine.generator.closeUpvals":                "unwind/close cleanup of a generator's open upvalues; cannot interrupt mid-close",
	"runtime/engine.agent.releaseStack":                   "guarded by ag.sp+stackHeadroom <= maxIdleStack (1<<16 << PollChunk)",
	"runtime/engine.agent.clearStale":                     "exit/unwind cleanup; oversized stacks dropped via releaseStack before clearing, remaining clear bounded by maxIdleStack (1<<16) and maxFrames (10000)",
	"runtime/engine.agent.appendFrame":                    "bounded by maxFrames (10000)",
	"runtime/engine.CopyWithin":                           "small overlapping copy bounded by poll.ChunkFor",
	"runtime/engine.tryCopyArgs":                          "short argument lists below poll.Interval",
	"runtime/engine.tryClearArgs":                         "short argument lists below poll.Interval",
	"runtime/engine.copyWithinSlow":                       "overlapping copy in polled chunks",
	"runtime/engine.ExecutionContext.sortIndexKeys":       "clears fixed 1<<16 radix histogram slice",
	"runtime/engine.agent.findUpval":                      "in-place copy guarded by len(ag.openUpvals)-i <= value.PollChunk; larger shifts stage with value.Copy",

	// internal/json
	"json.releaseScratch":        "guarded by cap(s) <= maxRetainedScratch (1<<16 << PollChunk)",
	"json.Stringifier.stringify": "defer cleanup when cap(w.stack) <= maxRetainedScratch (1<<16)",

	// internal/unorm
	"unorm.growNormChars":     "chunked loop at pollRunes with poller.Poll()",
	"unorm.countingSortBlock": "bounded by orderSortBlock (4096)",
	"unorm.symMerge":          "chunked loops at pollRunes with poller.Poll()",

	// internal/builtin
	"builtin.insertionSort":          "called only on small merge-sort runs (<= mergeSortMinRun)",
	"builtin.matchBatch.appendMatch": "tail copy after poll.Interval-chunked loop (len <= poll.Interval)",
	"builtin.copyASCIIString":        "called only on stack buffers <= chunkSize (4096)",
	"builtin.fillASCIIBytes":         "called only on stack buffers <= chunkSize (4096)",
	"builtin.readElements":           "private chunk helper called only from snapshotElements with len(dst) <= value.PollChunk",
	"builtin.fillRange":              "inside lockedRuns callback; pattern length <= poll.Interval*8 (<= 128 KiB << PollChunk)",
	"builtin.copyConverted":          "called only inside lockedRuns callback with n <= poll.Interval",
	"builtin.fillElements":           "called only from fillRange with len(b) <= poll.Interval*8 (<= 128 KiB << PollChunk)",

	// internal/localetag
	"localetag.lower": "guarded by len(s) <= pollStep || poller == nil",

	// internal/intl & internal/builtin/intl
	"intl/locale.cloneStrings":    "chunked loop at sortChunk (1<<14) with poller.Poll()",
	"intl/locale.replaceAliases":  "chunked left-shift loop at sortChunk (1<<14) with poller.Poll()",
	"builtin/intl.createCollator": "clears fixed-size realm cache map (maxCachedCollators)",
	"builtin/intl.asciiLower":     "guarded by len(s) <= chunk",

	// internal/wtf8
	"wtf8.copyStringChunks":   "copies one chunk at a time (<= pollChunk) in a polled loop",
	"wtf8.Buffer.Grow":        "low-level unpolled WTF-8 buffer growth; callers enforce size limits",
	"wtf8.LimitedBuffer.Grow": "copies existing buffer capped by LimitedBuffer.Limit",

	// internal/waiterlist
	"waiterlist.Lists.removeFirst": "clears removed waiter slots under mutex lock during Atomics.notify",
	"waiterlist.list.sweep":        "compacts live waiters under mutex lock during waiterlist sweep",
}

// TestDynamicValueSliceAndBulkBuiltinBoundary enforces that:
//  1. Dynamic make([]value.Value, ...) allocations outside internal/runtime/internal/heap go through checked
//     helpers (value.MakeValues/MakeValuesCap, engine.MakeValues/MakeValuesCap/MakeValuesInitialCap)
//     or are explicitly audited in dynamicValueSliceAllowlist.
//  2. Direct copy(...) and clear(...) calls in JS-input-facing runtime packages operate on fixed
//     arrays, small constant slices, chunked slices (<= value.PollChunk), or are explicitly
//     audited in bulkBuiltinAllowlist.
func TestDynamicValueSliceAndBulkBuiltinBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {

		var storageValueObj types.Object
		for _, p := range prog.pkgs {
			if p.path == storagePath {
				storageValueObj = p.pkg.Scope().Lookup("Value")
				break
			}
		}
		if storageValueObj == nil {
			t.Fatal("runtime/internal/heap.Value not found")
		}

		isValueSlice := func(typ types.Type) bool {
			sl, ok := types.Unalias(typ).(*types.Slice)
			if !ok {
				return false
			}
			named, ok := types.Unalias(sl.Elem()).(*types.Named)
			return ok && named.Obj() == storageValueObj
		}

		constInt := func(p *checkedPackage, expr ast.Expr) (int64, bool) {
			if expr == nil {
				return 0, false
			}
			tv, ok := p.info.Types[expr]
			if !ok || tv.Value == nil || tv.Value.Kind() != constant.Int {
				return 0, false
			}
			return constant.Int64Val(tv.Value)
		}

		isFixedSmallArg := func(p *checkedPackage, expr ast.Expr) bool {
			const maxSmall = int64(value.PollChunk)
			expr = ast.Unparen(expr)
			// Fixed-size array or slice of fixed-size array (e.g. buf[:], a.buf[:n]).
			checkArr := func(e ast.Expr) bool {
				t := p.info.TypeOf(e)
				if t == nil {
					return false
				}
				t = types.Unalias(t)
				if ptr, ok := t.(*types.Pointer); ok {
					t = types.Unalias(ptr.Elem())
				}
				if arr, ok := t.(*types.Array); ok && arr.Len() <= maxSmall {
					return true
				}
				if tv, ok := p.info.Types[e]; ok && tv.Value != nil && tv.Value.Kind() == constant.String && int64(len(constant.StringVal(tv.Value))) <= maxSmall {
					return true
				}
				return false
			}
			if checkArr(expr) {
				return true
			}
			if se, ok := expr.(*ast.SliceExpr); ok {
				if checkArr(se.X) {
					return true
				}
				if se.High != nil {
					if hi, ok := constInt(p, se.High); ok && hi <= maxSmall {
						return true
					}
					// Check min(lo+K, ...) where lo matches se.Low and 0 <= K <= maxSmall,
					// or min(K, ...) when se.Low == nil (or 0) and 0 <= K <= maxSmall.
					var lowVar *types.Var
					if se.Low != nil {
						if lowID, ok := ast.Unparen(se.Low).(*ast.Ident); ok {
							lowVar, _ = p.info.Uses[lowID].(*types.Var)
						}
					}
					matchesLow := func(side ast.Expr) bool {
						if lowVar == nil {
							return false
						}
						if sid, ok := ast.Unparen(side).(*ast.Ident); ok {
							return p.info.Uses[sid] == lowVar
						}
						return false
					}
					if call, ok := ast.Unparen(se.High).(*ast.CallExpr); ok {
						if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
							if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "min" {
								for _, arg := range call.Args {
									if v, ok := constInt(p, arg); ok && v >= 0 && v <= maxSmall {
										return true
									}
									if bin, ok := ast.Unparen(arg).(*ast.BinaryExpr); ok && bin.Op == token.ADD {
										if matchesLow(bin.X) {
											if v, ok := constInt(p, bin.Y); ok && v >= 0 && v <= maxSmall {
												return true
											}
										}
										if matchesLow(bin.Y) {
											if v, ok := constInt(p, bin.X); ok && v >= 0 && v <= maxSmall {
												return true
											}
										}
									}
								}
							}
						}
					}
				}
			}
			return false
		}

		usedMake := map[string]bool{}
		usedBulk := map[string]bool{}
		var makeCount, bulkCount int

		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !isLoopPollingTargetPkg(p.path) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) || strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					owner := shortOwner(p, fn)
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok || len(call.Args) == 0 {
							return true
						}
						id, ok := ast.Unparen(call.Fun).(*ast.Ident)
						if !ok {
							return true
						}
						bi, ok := p.info.Uses[id].(*types.Builtin)
						if !ok {
							return true
						}
						switch bi.Name() {
						case "make":
							if p.path == storagePath {
								return true
							}
							if !isValueSlice(p.info.TypeOf(call.Args[0])) {
								return true
							}
							// Allow small constant length/capacity make([]value.Value, K).
							allConstSmall := true
							for _, arg := range call.Args[1:] {
								v, ok := constInt(p, arg)
								if !ok || v > int64(poll.Interval) {
									allConstSmall = false
									break
								}
							}
							if allConstSmall {
								return true
							}
							if dynamicValueSliceAllowlist[owner] != "" {
								usedMake[owner] = true
							} else {
								makeCount++
								t.Errorf("%v: %s calls dynamic make([]value.Value, ...); use engine.MakeValues*/value.MakeValues* or allowlist", p.fset.Position(call.Pos()), owner)
							}
						case "copy":
							if len(call.Args) == 2 && (isFixedSmallArg(p, call.Args[0]) || isFixedSmallArg(p, call.Args[1])) {
								return true
							}
							if bulkBuiltinAllowlist[owner] != "" {
								usedBulk[owner] = true
							} else {
								bulkCount++
								t.Errorf("%v: %s calls copy(...) without chunked helper or allowlist", p.fset.Position(call.Pos()), owner)
							}
						case "clear":
							if len(call.Args) == 1 && isFixedSmallArg(p, call.Args[0]) {
								return true
							}
							if bulkBuiltinAllowlist[owner] != "" {
								usedBulk[owner] = true
							} else {
								bulkCount++
								t.Errorf("%v: %s calls clear(...) without chunked helper or allowlist", p.fset.Position(call.Pos()), owner)
							}
						}
						return true
					})
				}
			}
		}
		if makeCount > 0 || bulkCount > 0 {
			t.Logf("flagged dynamic make([]value.Value): %d, bulk copy/clear: %d", makeCount, bulkCount)
		}
		for _, name := range slices.Sorted(maps.Keys(dynamicValueSliceAllowlist)) {
			if !usedMake[name] {
				t.Errorf("%s needs no dynamicValueSliceAllowlist entry", name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(bulkBuiltinAllowlist)) {
			if !usedBulk[name] {
				t.Errorf("%s needs no bulkBuiltinAllowlist entry", name)
			}
		}
	})
}

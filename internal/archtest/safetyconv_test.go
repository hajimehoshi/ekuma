// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/ast"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"
)

// floatToInt64Allowlist lists non-numconv functions whose raw int64(float64) conversions have
// been verified against explicit range bounds (preventing arm64 2**63 saturation bugs).
var floatToInt64Allowlist = map[string]string{
	"xmath.isOdd": "bounded by 1<<53",
	"runtime/internal/heap.CompareInt64Number":            "bounded to [-2**63, 2**63)",
	"runtime/internal/heap.RealmNumberToString":           "bounded to [-9_999_999, 99_999_999]",
	"runtime/quiet.ArrayAtKernel":                         "clamped to [0, len)",
	"datetime.modulo":                                     "bounded by maxExactInt",
	"datetime.clockFields":                                "bounded by maxExactInt",
	"datetime.daysInYear":                                 "bounded by maxExactInt",
	"datetime.WeekDay":                                    "bounded by maxExactInt",
	"datetime.yearMonth":                                  "bounded by 1<<62",
	"datetime.HourFromTime":                               "bounded by maxTime",
	"datetime.MinFromTime":                                "bounded by maxTime",
	"datetime.SecFromTime":                                "bounded by maxTime",
	"datetime.locationZone.Offset":                        "bounded by maxTime",
	"runtime/engine.ExecutionContext.Wait":                "bounded wait timeout",
	"runtime/engine.agent.execFast":                       "guarded by numconv.InInt64Range",
	"runtime/engine.agent.exec":                           "guarded by numconv.InInt64Range",
	"temporal.int128FromFloat":                            "bounded by 1<<53 / ldexp(frac, 53)",
	"temporal.ToInternalDurationRecord":                   "validated duration integer fields",
	"temporal.ToInternalDurationRecordWith24HourDays":     "validated duration integer fields",
	"temporal.formatDecimal":                              "bounded by 1<<53",
	"temporal.SystemOffsetTimeZone":                       "bounded host timestamp",
	"builtin.arraySplice":                                 "clamped to [0, len]",
	"builtin.arraySearchNative":                           "clamped to [0, len]",
	"builtin.arrayAt":                                     "clamped to [0, len)",
	"builtin.arrayToSpliced":                              "clamped to [0, len]",
	"builtin.arrayWith":                                   "checked against [0, len)",
	"builtin.toIndex":                                     "checked against [0, MaxSafeInteger]",
	"builtin.dateStringOffset":                            "bounded date time value",
	"builtin.numericLastIndex":                            "clamped to [0, MaxSafeInteger]",
	"builtin.getRoundingIncrementOption":                  "bounded by maxIncrement",
	"builtin.dateToTemporalInstant":                       "bounded by maxTime",
	"builtin.instantFromEpochMilliseconds":                "bounded by maxEpochMs",
	"builtin.typedArrayAt":                                "clamped to [0, len)",
	"builtin/intl.dateTimeFormatData.handleDateTimeValue": "bounded by maxTime",
}

// TestFloatToInt64Conversions checks that raw int64(<float64>) conversions outside
// internal/numconv are explicitly audited, preventing arm64 2**63 saturation bugs.
func TestFloatToInt64Conversions(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		usedAllow := map[string]bool{}
		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) || p.path == modulePath+"/internal/numconv" {
				continue
			}
			for _, file := range p.files {
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					owner := shortOwner(&p, fn)
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok || len(call.Args) != 1 || !p.info.Types[call.Fun].IsType() {
							return true
						}
						dst, ok := p.info.TypeOf(call.Fun).Underlying().(*types.Basic)
						if !ok || dst.Kind() != types.Int64 {
							return true
						}
						src, ok := p.info.TypeOf(call.Args[0]).Underlying().(*types.Basic)
						if !ok || (src.Kind() != types.Float64 && src.Kind() != types.Float32) {
							return true
						}
						if floatToInt64Allowlist[owner] != "" {
							usedAllow[owner] = true
						} else {
							t.Errorf("%v: %s converts %s directly to int64; use numconv.TruncInt64 or numconv.ExactInt64", p.fset.Position(call.Pos()), owner, src.Name())
						}
						return true
					})
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(floatToInt64Allowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no floatToInt64Allowlist entry", name)
			}
		}
	})
}

// narrowingIntAllowlist lists non-test functions across runtime packages whose explicit
// int(int64|uint64|uint32) or uint(int64|uint64) conversions have been verified against explicit
// bounds that fit within 32 bits on GOARCH=386 and GOARCH=wasm.
var narrowingIntAllowlist = map[string]string{
	// internal/xmath
	"xmath.logDD": "IEEE 754 float64 exponent bits (<= 2047)",

	// internal/numconv
	"numconv.ExpBigInt":        "caller checks ExpBigIntBits <= MaxBigIntBits (<= math.MaxInt32)",
	"numconv.pow2WordCount":    "bit count bounded by MaxBigIntBits (<= math.MaxInt32)",
	"numconv.fixedPoint":       "IEEE 754 float64 exponent bits (<= 2047)",
	"numconv.isTie":            "IEEE 754 float64 exponent/shift (<= 2047)",
	"numconv.formatPow2Radix":  "IEEE 754 float64 exponent bits (<= 2047)",
	"numconv.formatSmallRadix": "IEEE 754 float64 exponent bits (<= 2047)",
	"numconv.schubfach":        "IEEE 754 float64 exponent bits (<= 2047)",

	// internal/bytecode
	"bytecode.operands.readMask": "register index bounded by bytecode register count (<= 65535)",

	// internal/regexp
	"regexp.parser.decimal": "clamped to math.MaxInt32 before converting to int",

	// internal/datetime
	"datetime.clockFields": "clamped to ms/s/min/hour ranges (<= 1000)",
	"datetime.yearMonth":   "month remainder of a division by 12 (0 to 11)",

	// internal/unorm
	"unorm.property.mapping": "offset into static Unicode decomposition table",

	// internal/runtime/internal/heap
	"runtime/internal/heap.NewSharedDataBlock":                "byteLength/maxByteLength checked against MaxBufferLength (min(1<<32-1, math.MaxInt) on non-wasm, 1 GiB on wasm; <= math.MaxInt)",
	"runtime/internal/heap.SharedDataBlock.byteLength":        "atomic byte length bounded by MaxBufferLength (min(1<<32-1, math.MaxInt) on non-wasm, 1 GiB on wasm; <= math.MaxInt)",
	"runtime/internal/heap.Object.seek":                       "stringPos bounded by MaxStringLength (<= math.MaxInt32)",
	"runtime/internal/heap.Object.slotRoom":                   "slot capacity bounded by existing Go slice cap (<= math.MaxInt)",
	"runtime/internal/heap.Object.slotsSlice":                 "slot capacity bounded by existing Go slice cap (<= math.MaxInt)",
	"runtime/internal/heap.Object.tryPackNums":                "checked o.length <= MaxPresizedElems",
	"runtime/internal/heap.Raw.ExtendSlots":                   "slot capacity bounded by existing Go slice cap (<= math.MaxInt)",
	"runtime/internal/heap.Raw.SlotRoom":                      "slot capacity bounded by existing Go slice cap (<= math.MaxInt)",
	"runtime/internal/heap.PollerTruncateElements":            "guarded by uint64(n) < uint64(len(...)) (an int)",
	"runtime/internal/heap.RealmAddIndex":                     "growElems guards int64(i) < maxDenseElems (<= math.MaxInt32/16 on 32-bit)",
	"runtime/internal/heap.RealmAppendElements":               "checked int64(int(n)) == n",
	"runtime/internal/heap.RealmAppendElementsOf":             "total validated by checkedArrayLength (<= math.MaxInt)",
	"runtime/internal/heap.ArrayBuilder.appendSlow":           "clamped to maxDenseValueSliceLen (<= math.MaxInt32/16 on 32-bit)",
	"runtime/internal/heap.ArrayBuilder.growValueCap":         "clamped to maxDenseValueSliceLen (<= math.MaxInt32/16 on 32-bit)",
	"runtime/internal/heap.appendValueSlow":                   "clamped to maxDenseValueSliceLen (<= math.MaxInt32/16 on 32-bit)",
	"runtime/internal/heap.valueRoom":                         "clamped to maxDenseValueSliceLen (<= math.MaxInt32/16 on 32-bit)",
	"runtime/internal/heap.RealmPart.ArrayCreate":             "guarded by length <= maxPresizedBoxedElems",
	"runtime/internal/heap.RealmCopyElementsSpliced":          "newLen bounded by denseSliceLimit and start+skip <= n == len(elems)",
	"runtime/internal/heap.RealmCopyElementsWithin":           "checked to, from, count against int64(o.ElemCount()) (an int)",
	"runtime/internal/heap.RealmFillElements":                 "start bounded by o.ElemCount() and end by denseSliceLimit",
	"runtime/internal/heap.RealmJoinStrings":                  "checked est against MaxStringLength and poll.Interval",
	"runtime/internal/heap.RealmJoinWouldOverflowFrom":        "checked start against int64(len(elems)) (an int)",
	"runtime/internal/heap.MakeValues":                        "guarded by 0 <= n <= maxDenseValueSliceLen (<= math.MaxInt)",
	"runtime/internal/heap.MakeValuesCap":                     "guarded by 0 <= n <= maxDenseValueSliceLen (<= math.MaxInt)",
	"runtime/internal/heap.RealmNewArrayCopyOfLength":         "called only with n <= MaxInlineObjectValues (16)",
	"runtime/internal/heap.RealmSetSparseIndex":               "growElems guards int64(i) < maxDenseElems (<= math.MaxInt32/16 on 32-bit)",
	"runtime/internal/heap.RealmSpliceElements":               "checked int64(int(n)) == n and start+del <= length == o.ElemCount()",
	"runtime/internal/heap.RealmPart.appendPackedJSONNumbers": "est capped to min(est, 65536) and maxLen (<= MaxStringLength)",
	"runtime/internal/heap.RealmPart.densify":                 "checked end <= maxDenseElems and count <= len(keys) (an int)",
	"runtime/internal/heap.RealmPart.joinPackedNumbers":       "checked est against MaxStringLength and poll.Interval",
	"runtime/internal/heap.RealmPart.joinShort":               "bounded to short joined strings (<= 256 bytes)",
	"runtime/internal/heap.TypedArrayElementBytes":            "guarded by uint(i) < uint(n) where n is an int <= MaxBufferLength",
	"runtime/internal/heap.TypedArray.Length":                 "byte length bounded by MaxBufferLength (min(1<<32-1, math.MaxInt) on non-wasm, 1 GiB on wasm; <= math.MaxInt)",
	"runtime/internal/heap.TypedArrayGet":                     "guarded by uint(i) < uint(t.fixedLength) (an int)",
	"runtime/internal/heap.typedArrayGetSlow":                 "guarded by uint64(i) <= math.MaxInt",
	"runtime/internal/heap.promoteReverseFill":                "guarded by o.length <= denseArrayIndices (1024)",
	"runtime/internal/heap.weakPrims.grow":                    "masked by uint32(len(slots)-1) where len(slots) is an int",
	"runtime/internal/heap.weakPrims.probe":                   "masked by uint32(len(slots)-1) where len(slots) is an int",

	// internal/runtime/collection
	"runtime/internal/heap.MaxCollectionEntries": "bounded by the fixed table capacity of 1 << 24",
	"runtime/collection.Table.resize":            "proportional share n * kind / live where kind <= live and n is an int",

	// internal/runtime/quiet
	"runtime/quiet.AdvanceStringIndex":       "checked i < int64(s.StringLength()) (<= MaxStringLength)",
	"runtime/quiet.ArrayIterator.stepShared": "guarded by i < int64(n) where n is typed array int length",
	"runtime/quiet.RegExpExecKernel":         "checked 0 <= lastIndex <= int64(s.StringLength()) (<= MaxStringLength)",
	"runtime/quiet.RegExpTestKernel":         "checked 0 <= lastIndex <= int64(s.StringLength()) (<= MaxStringLength)",
	"runtime/quiet.SplitUnmodified":          "clamped to int64(size) and AdvanceStringIndex (<= MaxStringLength + 1)",
	"runtime/quiet.MatchGlobalUnmodified":    "AdvanceStringIndex bounded by s.StringLength() (<= MaxStringLength + 1)",
	"runtime/quiet.ReplaceUnmodified":        "AdvanceStringIndex of pos <= s.StringLength() (<= MaxStringLength + 1)",

	// internal/runtime/engine
	"runtime/engine.ExecutionContext.bigIntParseLimit":     "clamped to MaxBigIntBits (1 << 30)",
	"runtime/engine.ExecutionContext.NewArrayBufferObject": "checked against MaxBufferLength (min(1<<32-1, math.MaxInt) on non-wasm, 1 GiB on wasm; <= math.MaxInt)",
	"runtime/engine.ExecutionContext.TransferArrayBuffer":  "checked against MaxBufferLength (min(1<<32-1, math.MaxInt) on non-wasm, 1 GiB on wasm; <= math.MaxInt)",
	"runtime/engine.ExecutionContext.arith":                "Lsh checked against MaxBigIntBits (<= math.MaxInt32); Rsh checked <= 1<<30",
	"runtime/engine.ExecutionContext.defineOwnProperty":    "guarded by uint(k.Idx()) < uint(s.StringLength()) (an int)",
	"runtime/engine.ExecutionContext.getIndex":             "guarded by uint(i) < uint(StringLength()) (an int)",
	"runtime/engine.ExecutionContext.getOwnProperty":       "guarded by uint(k.Idx()) < uint(s.StringLength()) (an int)",
	"runtime/engine.ExecutionContext.indexString":          "guarded by i < indexStringCount",
	"runtime/engine.ExecutionContext.tailArrayLike":        "clamped to MaxCallArgs (1<<24)",
	"runtime/engine.ExecutionContext.typedArraySet":        "guarded by uint(i) < uint(t.FixedLength()) (an int)",
	"runtime/engine.ExecutionContext.typedArraySetElement": "guarded by uint64(i) <= math.MaxInt",
	"runtime/engine.InitialArrayLikeCap":                   "clamped to [0, 1024]",
	"runtime/engine.agent.exec":                            "guarded by uint(j) < uint(o.Raw().BoxedElemCount()) (an int)",
	"runtime/engine.agent.execFast":                        "guarded by int64(length) < math.MaxInt or uint(idx) < uint(count) (an int)",
	"runtime/engine.agent.execQuiet":                       "guarded by 0 <= j < int64(v.StringLength()) (an int)",
	"runtime/engine.bigIntMagnitude":                       "splits uint64 into 32-bit big.Word halves when bits.UintSize == 32",
	"runtime/engine.compareBigFloat":                       "IEEE 754 float64 exponent bits (<= 2047)",

	// internal/temporal
	"temporal.balanceISOYearMonth":            "bounded Temporal ISO month/year range",
	"temporal.CalendarDateUntil":              "bounded Temporal ISO year/month/day range",
	"temporal.EpochDaysToISODate":             "bounded Temporal epoch days (<= +-1e8)",
	"temporal.ISODate.DayOfWeek":              "modulo 7 result in [1, 7]",
	"temporal.ISODate.dayOfYear":              "day of year in [1, 366]",
	"temporal.ParseTimeZoneIdentifier":        "bounded UTC offset minutes/seconds",
	"temporal.appendDateTimeUTCOffsetRounded": "bounded UTC offset hours/minutes/seconds",
	"temporal.appendFractionalSeconds":        "sub-second digits (< 1e9)",
	"temporal.appendUTCOffsetNanoseconds":     "bounded UTC offset hours/minutes/seconds",
	"temporal.scanner.timeSpec":               "sub-second ms/us/ns (< 1000)",
	"temporal.timeFromNanosecondOfDay":        "time-of-day fields (hour/min/sec/ms/us/ns < 1000)",

	// internal/unicode/cldr
	"unicode/cldr.blocks.inflate": "guarded by size <= math.MaxInt32-bytes.MinRead",

	// internal/intl/...
	"intl/calendar.Calendar.Date":               "bounded calendar year/month/day range",
	"intl/calendar.Calendar.balanceMonths":      "bounded calendar year/month range",
	"intl/calendar.Calendar.eastAsianDate":      "bounded East Asian calendar year/month/day range",
	"intl/calendar.coptic.yearOf":               "bounded calendar year range",
	"intl/calendar.eastAsian.yearOf":            "bounded East Asian calendar year range",
	"intl/calendar.eastAsianYear.daysInMonth":   "bitfield extracting 29 or 30 days",
	"intl/calendar.eastAsianYear.leapMonth":     "bitfield extracting month 0..12",
	"intl/calendar.gregorian.yearOf":            "bounded calendar year range",
	"intl/calendar.hebrew.yearOf":               "bounded calendar year range",
	"intl/calendar.indian.yearOf":               "bounded calendar year range",
	"intl/calendar.persian.yearOf":              "bounded calendar year range",
	"intl/calendar.tabularHijri.yearOf":         "bounded calendar year range",
	"intl/calendar.temporalCalendar.DateAdd":    "bounded Temporal calendar date range",
	"intl/calendar.temporalCalendar.DateUntil":  "bounded Temporal calendar date range",
	"intl/calendar.temporalCalendar.surpasses":  "bounded Temporal calendar date range",
	"intl/collate.Collator.generate":            "index into static CLDR collation table",
	"intl/collate.appendValue":                  "index/length in static CLDR collation table",
	"intl/collate.decodeTailoring":              "bitfields decoded from static CLDR tailoring entry",
	"intl/collate.matchRootContraction":         "index/length in static CLDR contraction table",
	"intl/collate.rootCandidates.find":          "index into static CLDR contraction table",
	"intl/collate.rootCandidates.longestPrefix": "index into static CLDR contraction table",
	"intl/collate.rootCandidates.maxNextCC":     "index into static CLDR contraction table",
	"intl/collate.rootValue":                    "index into static CLDR trie table",
	"intl/date.civil":                           "bounded JS Date civil year/month/day/time fields",
	"intl/number.Formatter.digitParts":          "bounded digit/fraction counts (<= MaxStringLength)",
	"intl/number.decimalFromAdjusted":           "bounded decimal exponent range",
	"intl/segment.graphemeOf":                   "index into static Unicode segmenter table",
	"intl/segment.incbOf":                       "index into static Unicode segmenter table",
	"intl/segment.scriptOf":                     "index into static Unicode segmenter table",
	"intl/segment.sentenceOf":                   "index into static Unicode segmenter table",
	"intl/segment.wordOf":                       "index into static Unicode segmenter table",
	"intl/segment.wordTrie.child":               "index into static Unicode dictionary trie",

	// internal/builtin
	"builtin.arrayMap":              "clamped to min(l.n, int64(storage.ElementCount(...))), an int",
	"builtin.arrayFilter":           "clamped to min(l.n, int64(storage.ElementCount(...))), an int",
	"builtin.arraySort":             "clamped to min(n, int64(storage.ElementCount(...))), an int",
	"builtin.writeSeparators":       "checked count <= int64(b.Limit) (<= MaxStringLength)",
	"builtin.flattenIntoArray":      "clamped to [1, poll.Interval]",
	"builtin.newFlatCollector":      "clamped to max(min(l, int64(storage.ElementCount(...)), maxArrayFromPresize), 8), an int",
	"builtin.arrayBufferResize":     "checked n <= int64(b.MaxByteLength()) (<= MaxBufferLength)",
	"builtin.sharedArrayBufferGrow": "checked n <= int64(b.MaxByteLength()) (<= MaxBufferLength)",
	"builtin.validateAtomicAccess":  "checked 0 <= i < int64(n) (typed array length <= MaxBufferLength)",
	"builtin.truncateBigIntBits":    "checked width <= MaxBigIntBits via CheckBigIntBits",
	"builtin.dataViewConstructor":   "checked offset and viewLength against int64(b.ByteLength()) (<= MaxBufferLength)",
	"builtin.builtinExecRaw":        "checked 0 <= lastIndex <= int64(s.StringLength()) (<= MaxStringLength)",
	"builtin.regExpSplit":           "clamped to int64(size) and AdvanceStringIndex of q < size (<= MaxStringLength + 1)",
	"builtin.stringPadNative":       "checked target <= MaxStringLength (need, reps, rem <= MaxStringLength)",
	"builtin.stringSplit":           "clamped to min(uint64(s.StringLength()), uint64(limit)) (<= MaxStringLength)",
	"builtin.replacementCapacity":   "checked 0 <= size <= MaxStringLength",
	"builtin.newTypedArray":         "validated n*size <= MaxBufferLength via NewArrayBufferObject",
	"builtin.constructTypedArray":   "checked offset, newByteLength <= b.ByteLength() and n <= MaxBufferLength via newTypedArray",
	"builtin.typedArrayFrom":        "checked n <= constructed typed array length (<= MaxBufferLength) via createFromConstructor",
	"builtin.setTypedArrayFrom":     "checked float64(srcLen)+offset <= float64(targetLen) (<= MaxBufferLength)",
	"builtin/intl.joinLocaleRun":    "checked count <= int64(b.Limit) (<= MaxStringLength)",
}

// TestNarrowingIntConversions checks that explicit int(int64|uint64|uint32) and
// uint(int64|uint64) conversions across all non-test runtime packages in the module are audited
// against 32-bit truncation and sign-wrap bugs.
func TestNarrowingIntConversions(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		usedAllow := map[string]bool{}
		for _, p := range prog.pkgs {
			if !isRuntimeModulePkg(p.path) {
				continue
			}
			for _, file := range p.files {
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					owner := shortOwner(&p, fn)
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok || len(call.Args) != 1 || !p.info.Types[call.Fun].IsType() {
							return true
						}
						dst, ok := p.info.TypeOf(call.Fun).Underlying().(*types.Basic)
						if !ok || (dst.Kind() != types.Int && dst.Kind() != types.Uint) {
							return true
						}
						src, ok := p.info.TypeOf(call.Args[0]).Underlying().(*types.Basic)
						if !ok {
							return true
						}
						narrowing := false
						switch dst.Kind() {
						case types.Int:
							narrowing = src.Kind() == types.Int64 || src.Kind() == types.Uint64 || src.Kind() == types.Uint32
						case types.Uint:
							narrowing = src.Kind() == types.Int64 || src.Kind() == types.Uint64
						}
						if !narrowing {
							return true
						}
						if narrowingIntAllowlist[owner] != "" {
							usedAllow[owner] = true
						} else {
							t.Errorf("%v: %s narrows %s to %s; keep wider type or check/bound for 32-bit targets", p.fset.Position(call.Pos()), owner, src.Name(), dst.Name())
						}
						return true
					})
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(narrowingIntAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no narrowingIntAllowlist entry", name)
			}
		}
	})
}

// TestTemporalSlotConstructors checks that Temporal internal slot structs in internal/builtin
// are constructed only through their limit-validating make*Slots constructors, preventing new
// conversion paths from bypassing range checks.
func TestTemporalSlotConstructors(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var builtinPkg *checkedPackage
		for i := range prog.pkgs {
			if prog.pkgs[i].path == modulePath+"/internal/builtin" {
				builtinPkg = &prog.pkgs[i]
				break
			}
		}
		if builtinPkg == nil {
			t.Fatal("internal/builtin package not found")
		}

		slotConstructors := map[string]string{
			"plainDateSlots":      "builtin.makePlainDateSlots",
			"plainDateTimeSlots":  "builtin.makePlainDateTimeSlots",
			"plainYearMonthSlots": "builtin.makePlainYearMonthSlots",
			"plainMonthDaySlots":  "builtin.makePlainMonthDaySlots",
			"plainTimeSlots":      "builtin.makePlainTimeSlots",
			"instantSlots":        "builtin.makeInstantSlots",
			"zonedDateTimeSlots":  "builtin.makeZonedDateTimeSlots",
			"durationSlots":       "builtin.makeDurationSlots",
		}
		slotTypes := map[types.Object]string{}
		for name := range slotConstructors {
			obj := builtinPkg.pkg.Scope().Lookup(name)
			if obj == nil {
				t.Fatalf("internal/builtin.%s not found", name)
			}
			slotTypes[obj] = name
		}

		used := map[string]bool{}
		checkType := func(pos ast.Node, typ types.Type, owner string) {
			nt, ok := types.Unalias(typ).(*types.Named)
			if !ok {
				return
			}
			slotName, ok := slotTypes[nt.Obj()]
			if !ok {
				return
			}
			want := slotConstructors[slotName]
			if owner == want {
				used[slotName] = true
				return
			}
			t.Errorf("%v: %s constructs %s directly; use %s", builtinPkg.fset.Position(pos.Pos()), owner, slotName, want)
		}

		for _, file := range builtinPkg.files {
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						vs, ok := spec.(*ast.ValueSpec)
						if !ok {
							continue
						}
						for _, val := range vs.Values {
							ast.Inspect(val, func(n ast.Node) bool {
								if lit, ok := n.(*ast.CompositeLit); ok {
									checkType(lit, builtinPkg.info.TypeOf(lit), "package-level init")
								}
								return true
							})
						}
					}
				case *ast.FuncDecl:
					if d.Body == nil {
						continue
					}
					owner := shortOwner(builtinPkg, d)
					ast.Inspect(d.Body, func(n ast.Node) bool {
						switch n := n.(type) {
						case *ast.CompositeLit:
							checkType(n, builtinPkg.info.TypeOf(n), owner)
						case *ast.CallExpr:
							if len(n.Args) == 0 {
								return true
							}
							id, ok := ast.Unparen(n.Fun).(*ast.Ident)
							if !ok {
								return true
							}
							bi, ok := builtinPkg.info.Uses[id].(*types.Builtin)
							if !ok || bi.Name() != "new" {
								return true
							}
							checkType(n, builtinPkg.info.TypeOf(n.Args[0]), owner)
						}
						return true
					})
				}
			}
		}

		for _, name := range slices.Sorted(maps.Keys(slotConstructors)) {
			if !used[name] {
				t.Errorf("%s is never constructed in %s", name, slotConstructors[name])
			}
		}
	})
}

// bigIntConstructorUsers lists non-test functions outside internal/runtime/internal/heap that intentionally
// call unchecked storage BigInt constructors (NewBigInt, NewBigIntFromWords, BigIntFromInt64,
// SetBigInt64, ArithBigInt64, ValueAccumulateBigInt) instead of ExecutionContext.NewBigInt*.
// Every new BigInt fast path or construction site must verify MaxBigIntResultBits (including
// sub-64-bit limits) before being added here.
var bigIntConstructorUsers = map[string]string{
	"runtime/engine.ExecutionContext.NewBigInt":       "checked wrapper: calls CheckBigIntBits",
	"runtime/engine.ExecutionContext.NewBigIntInt64":  "checked wrapper: calls CheckBigIntBits when below MaxBigInt64Bits",
	"runtime/engine.ExecutionContext.NewBigIntUint64": "checked wrapper: calls CheckBigIntBits",
	"runtime/engine.ExecutionContext.HostBigInt":      "checked wrapper: calls CheckBigIntBits before BigIntFromInt64 or NewBigInt",
	"runtime/engine.HostBigIntValue":                  "checked wrapper: panics above MaxBigIntBits",
	"runtime/engine.ExecutionContext.makeBigIntInto":  "calls CheckBigIntBits before NewBigIntFromWords or AccumulateBigInt",
	"runtime/engine.ExecutionContext.addSubBigInts":   "calls CheckBigIntBits before NewBigInt",
	"runtime/engine.ExecutionContext.mulBigInts":      "returns 0n or calls CheckBigIntBits before NewBigInt",
	"runtime/engine.ExecutionContext.addValues":       "guarded by MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"runtime/engine.ExecutionContext.arith":           "fast path guarded by MaxBigIntResultBits >= storage.MaxBigInt64Bits; slow path checks CheckBigIntBits (div/mod do not grow magnitude)",
	"runtime/engine.ExecutionContext.negate":          "negation preserves magnitude bit length",
	"runtime/engine.ExecutionContext.bitNot":          "fast path guarded by MaxBigIntResultBits >= storage.MaxBigInt64Bits; slow path calls CheckBigIntBits",
	"runtime/engine.ExecutionContext.step":            "fast path guarded by MaxBigIntResultBits >= storage.MaxBigInt64Bits; slow path passes +/-1n to addBigInts",
	"runtime/engine.ExecutionContext.linkFunc":        "links BigInt constant literals bounded during parsing by MaxBigIntBits",
	"runtime/engine.agent.exec":                       "guarded by ag.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"runtime/engine.agent.execFast":                   "guarded by ag.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"runtime/engine.agent.execQuiet":                  "guarded by ag.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"runtime/engine.agent.quietBigInt64":              "guarded by ag.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"runtime/quiet.BigIntConstructorKernel":           "guarded by q.Realm.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
}

// TestBigIntConstructorBoundary checks that direct references to unchecked storage BigInt
// constructors outside internal/runtime/internal/heap are confined to an explicit allowlist, so new BigInt
// fast paths or built-ins cannot silently bypass MaxBigIntResultBits (including sub-64-bit limits).
func TestBigIntConstructorBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var storagePkg *types.Package
		for _, p := range prog.engine {
			if p.path == storagePath {
				storagePkg = p.pkg
				break
			}
		}
		if storagePkg == nil {
			t.Fatal("internal/runtime/internal/heap package not found")
		}

		guarded := map[types.Object]string{}
		for _, name := range []string{
			"NewBigInt",
			"NewBigIntFromWords",
			"BigIntFromInt64",
			"SetBigInt64",
			"ArithBigInt64",
			"ValueAccumulateBigInt",
		} {
			obj := storagePkg.Scope().Lookup(name)
			if obj == nil {
				t.Fatalf("runtime/internal/heap.%s not found", name)
			}
			guarded[obj] = "runtime/internal/heap." + name
		}

		usedAllow := map[string]bool{}
		inspect := func(p *checkedPackage, node ast.Node, owner string) {
			ast.Inspect(node, func(n ast.Node) bool {
				id, ok := n.(*ast.Ident)
				if !ok {
					return true
				}
				ctor, ok := guarded[used(p.info.Uses[id])]
				if !ok {
					return true
				}
				if bigIntConstructorUsers[owner] != "" {
					usedAllow[owner] = true
				} else {
					t.Errorf("%v: %s uses unchecked %s; use ExecutionContext.NewBigInt* or guard MaxBigIntResultBits >= storage.MaxBigInt64Bits and allowlist",
						p.fset.Position(id.Pos()), owner, ctor)
				}
				return true
			})
		}

		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) || p.path == storagePath {
				continue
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
								inspect(&p, val, p.pkg.Name()+".init")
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
		for _, name := range slices.Sorted(maps.Keys(bigIntConstructorUsers)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no bigIntConstructorUsers entry", name)
			}
		}
	})
}

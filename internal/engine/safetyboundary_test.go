// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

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
)

// TestFrameInvariantBoundary checks that dynamic scopes and generator attachments go through
// the frame methods that clear plainReturn, so fast returns never leave stale state on reused
// frame slots.
func TestFrameInvariantBoundary(t *testing.T) {
	prog := checkProgram(t, "../../...")
	scopesField := prog.field(t, "frame", "scopes")
	genField := prog.field(t, "frame", "gen")

	checkWrites := func(field *types.Var, what string, owners []string) {
		for _, p := range prog.pkgs {
			if !p.isEngine() {
				continue
			}
			for _, file := range p.files {
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					owner := prog.owner(&p, decl, owners)
					allowed := slices.Contains(owners, owner)
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						as, ok := n.(*ast.AssignStmt)
						if !ok {
							return true
						}
						for _, lhs := range as.Lhs {
							sel, ok := ast.Unparen(lhs).(*ast.SelectorExpr)
							if !ok {
								continue
							}
							if p.info.Uses[sel.Sel] == field && !allowed {
								t.Errorf("%v: %s writes %s directly (must use frame helper)", p.fset.Position(sel.Pos()), owner, what)
							}
						}
						return true
					})
				}
			}
		}
	}

	checkWrites(scopesField, "frame.scopes", []string{
		"frame.pushScope",
		"frame.leaveScopes",
		"frame.attachGenerator",
		"agent.pushFrame",
	})
	checkWrites(genField, "frame.gen", []string{
		"frame.attachGenerator",
		"agent.pushFrame",
	})
}

// TestHostContextBoundary checks that hostContext mutations, SetContinuationData calls, and
// hasDetachedGlobal checks inside internal/engine stay confined to the unified jobEnvelope
// entry points and explicitly allowlisted boundaries.
func TestHostContextBoundary(t *testing.T) {
	prog := checkProgram(t, "../../...")
	hostFields := map[types.Object]string{
		prog.field(t, "hostContext", "continuationData"): "hostContext.continuationData",
		prog.field(t, "hostContext", "enteredRealm"):     "hostContext.enteredRealm",
		prog.field(t, "agent", "hostContext"):            "agent.hostContext",
	}
	setContFuncs := prog.function(t, "agent.SetContinuationData")
	detachedFuncs := prog.function(t, "agent.hasDetachedGlobal")

	writeOwners := []string{
		"agent.SetContinuationData",
		"jobEnvelope.enter",
		"ExecutionContext.enter",
		"Script.CallScript",
	}
	setContOwners := []string{
		"jobEnvelope.enter",
	}
	detachedOwners := []string{
		"jobEnvelope.hasDetachedGlobal",
		"ExecutionContext.QueueMicrotask",
		"ExecutionContext.importCall",
	}

	usedWrite := map[string]bool{}
	usedSetCont := map[string]bool{}
	usedDetached := map[string]bool{}

	for _, p := range prog.pkgs {
		if !p.isEngine() {
			continue
		}
		for _, file := range p.files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				writeOwner := prog.owner(&p, decl, writeOwners)
				writeAllowed := slices.Contains(writeOwners, writeOwner)
				setContOwner := prog.owner(&p, decl, setContOwners)
				setContAllowed := slices.Contains(setContOwners, setContOwner)
				detachedOwner := prog.owner(&p, decl, detachedOwners)
				detachedAllowed := slices.Contains(detachedOwners, detachedOwner)

				ast.Inspect(fn.Body, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.AssignStmt:
						for _, lhs := range n.Lhs {
							sel, ok := ast.Unparen(lhs).(*ast.SelectorExpr)
							if !ok {
								continue
							}
							if what := hostFields[used(p.info.Uses[sel.Sel])]; what != "" {
								if writeAllowed {
									usedWrite[writeOwner] = true
								} else {
									t.Errorf("%v: %s writes %s directly (must use jobEnvelope)", p.fset.Position(sel.Pos()), writeOwner, what)
								}
							}
						}
					case *ast.Ident:
						obj := used(p.info.Uses[n])
						if obj == nil {
							return true
						}
						if slices.Contains(setContFuncs, obj) {
							if setContAllowed {
								usedSetCont[setContOwner] = true
							} else {
								t.Errorf("%v: %s calls agent.SetContinuationData directly (must use jobEnvelope.enter)", p.fset.Position(n.Pos()), setContOwner)
							}
						}
						if slices.Contains(detachedFuncs, obj) {
							if detachedAllowed {
								usedDetached[detachedOwner] = true
							} else {
								t.Errorf("%v: %s calls agent.hasDetachedGlobal directly (must use jobEnvelope.hasDetachedGlobal)", p.fset.Position(n.Pos()), detachedOwner)
							}
						}
					}
					return true
				})
			}
		}
	}

	for _, name := range writeOwners {
		if !usedWrite[name] {
			t.Errorf("%s needs no hostContext write allowlist entry", name)
		}
	}
	for _, name := range setContOwners {
		if !usedSetCont[name] {
			t.Errorf("%s needs no agent.SetContinuationData allowlist entry", name)
		}
	}
	for _, name := range detachedOwners {
		if !usedDetached[name] {
			t.Errorf("%s needs no agent.hasDetachedGlobal allowlist entry", name)
		}
	}
}

// shortOwner returns a compact package-qualified name for a function declaration.
func shortOwner(p *checkedPackage, fn *ast.FuncDecl) string {
	f, ok := p.info.Defs[fn.Name].(*types.Func)
	if !ok {
		return fn.Name.Name
	}
	pkg := "ekuma"
	if p.path != modulePath {
		pkg = strings.TrimPrefix(p.path, modulePath+"/")
		pkg = strings.TrimPrefix(pkg, "internal/")
	}
	if r := f.Signature().Recv(); r != nil {
		return pkg + "." + namedType(r.Type()).Obj().Name() + "." + f.Name()
	}
	return pkg + "." + f.Name()
}

// nilPollAllowlist lists non-test terminal callers that intentionally pass nil to a poll func()
// parameter on provably bounded inputs, context-free public Go APIs, or test/conformance harnesses.
// Generic "unpolled convenience wrapper" entries are forbidden.
var nilPollAllowlist = map[string]string{
	"wtf8.DisplayUTF8":                                 "bounded to maxDisplayBytes (1 KiB)",
	"bytecode.disassembler.position":                   "debug bytecode disassembler",
	"storage.Space.ErrorOf":                            "context-free public Go API (ScriptError.Error)",
	"storage.errorStack":                               "context-free public Go API (ScriptError.Error)",
	"storage.displayBigInt":                            "bounded to maxDisplayBigIntBits",
	"storage.IsCanonicalNumericString":                 "bounded numeric property key string",
	"quiet.isWellFormedBounded":                        "bounded to maxRegExpKernelBytes (64 KiB)",
	"quiet.findLiteral":                                "bounded to maxRegExpKernelBytes (64 KiB)",
	"engine.GoString":                                  "context-free public Go API (Value.String)",
	"engine.HostStringText":                            "context-free public Go API (NewFunction, ValueOf)",
	"engine.ExecutionContext.linkShared":               "context-free public Go API (BindScript) must run to completion without throwing InterruptSignal outside enter",
	"engine.ExecutionContext.BindModule":               "context-free public Go API (BindModule) must run to completion without throwing InterruptSignal outside enter",
	"engine.ExecutionContext.trimShortString":          "bounded to shortstrings.MaxBytes (8 bytes)",
	"temporal.SystemTimeZone":                          "bounded host time zone identifier",
	"temporal.CanonicalizeCalendar":                    "bounded to maxCalendarIDLen (32 bytes)",
	"ekuma.VM.SetLocale":                               "context-free public Go API (VM.SetLocale)",
	"intl/locale.parseReplacement":                     "bounded CLDR alias replacement entry",
	"intl/locale.lookupLikelySubtags":                  "bounded CLDR likely-subtags entry",
	"intl/locale.newRegionalLocale":                    "bounded CLDR available locale without variants",
	"intl/locale.likelyIndex.add":                      "bounded CLDR available locale identifier",
	"intl/locale.likelyIndex.matchLanguage":            "bounded CLDR available locale prefix",
	"intl/locale.fromHost":                             "bounded host environment locale name",
	"intl/locale.parent":                               "bounded CLDR locale identifier",
	"intl/locale.regionOfSubdivision":                  "bounded subdivision identifier",
	"intl/number.newDecimal":                           "bounded float decimal value",
	"intl/number.PluralFormatter.formatWithIdentity":   "bounded plural number format",
	"intl/number.Formatter.exponentParts":              "bounded int exponent string",
	"intl/date.NewFormatter":                           "bounded resolved CLDR locale tag",
	"intl/date.Formatter.signedNum":                    "bounded formatted date/time numeric field",
	"intl/date.Formatter.field":                        "bounded fractional second digits",
	"intl/date.dayPeriodRulesOf":                       "bounded resolved CLDR locale tag",
	"intl/date.makeGeneratorKey":                       "bounded resolved CLDR locale tag",
	"intl/date.newGenerator":                           "bounded resolved CLDR locale tag",
	"intl/date.parseLocale":                            "bounded resolved CLDR locale identifier",
	"intl/date.zoneFormatter.wrapGMT":                  "bounded GMT offset string",
	"intl/duration.decimal":                            "bounded duration decimal value",
	"intl/duration.Formatter.formatNumeric":            "bounded duration numeric field",
	"intl/duration.Formatter.Format":                   "bounded duration numeric field",
	"intl/duration.Formatter.listParts":                "bounded duration fields (<= 10 units)",
	"builtin/intl.sortCollationTypes":                  "bounded resolved CLDR available locale",
	"builtin/intl.calendarsOf":                         "bounded resolved CLDR available locale",
	"intl/collate.rootShiftedQuaternaries":             "used only by ICU conformance harness",
	"icutest.identicalOrder":                           "ICU conformance test harness",
	"icutest.runOrderedCollation":                      "ICU conformance test harness",
	"icutest.localeCollationSettings":                  "ICU conformance test harness",
	"icutest.collationSettings.compareAt":              "ICU conformance test harness",
	"icutest.jsCollationString":                        "ICU conformance test harness",
	"icutest.datePatternSuite.checkDefaultHourPattern": "ICU conformance test harness",
	"icutest.runLocaleMatcher":                         "ICU conformance test harness",
	"icutest.matcherGroup.inputs":                      "ICU conformance test harness",
	"icutest.matcherLocaleList":                        "ICU conformance test harness",
	"jstest.repeatable":                                "JavaScript conformance test harness",
}

// TestNoNilPoll checks that non-test code does not pass literal nil to a poll.Poller
// parameter unless explicitly allowlisted, preventing uninterruptible loops on large inputs.
func TestNoNilPoll(t *testing.T) {
	for name, reason := range nilPollAllowlist {
		lower := strings.ToLower(reason)
		if strings.Contains(lower, "wrapper") || strings.Contains(lower, "convenience") {
			t.Errorf("nilPollAllowlist[%q] uses forbidden wrapper justification %q", name, reason)
		}
	}
	prog := checkProgram(t, "../../...")
	var pollerObj types.Object
	for _, p := range prog.pkgs {
		if p.path == modulePath+"/internal/poll" {
			pollerObj = p.pkg.Scope().Lookup("Poller")
			break
		}
	}
	if pollerObj == nil {
		t.Fatal("poll.Poller not found")
	}
	usedAllow := map[string]bool{}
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
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					sig, ok := p.info.TypeOf(call.Fun).Underlying().(*types.Signature)
					if !ok || p.info.Types[call.Fun].IsType() {
						return true
					}
					for i := range min(sig.Params().Len(), len(call.Args)) {
						param := sig.Params().At(i)
						named, ok := types.Unalias(param.Type()).(*types.Named)
						if !ok || named.Obj() != pollerObj {
							continue
						}
						if p.info.Types[call.Args[i]].IsNil() {
							if nilPollAllowlist[owner] != "" {
								usedAllow[owner] = true
							} else {
								t.Errorf("%v: %s passes nil to poll.Poller parameter", p.fset.Position(call.Args[i].Pos()), owner)
							}
						}
					}
					return true
				})
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(nilPollAllowlist)) {
		if !usedAllow[name] {
			t.Errorf("%s needs no nilPollAllowlist entry", name)
		}
	}
}

// floatToInt64Allowlist lists non-numconv functions whose raw int64(float64) conversions have
// been verified against explicit range bounds (preventing arm64 2**63 saturation bugs).
var floatToInt64Allowlist = map[string]string{
	"xmath.isOdd":                                         "bounded by 1<<53",
	"storage.CompareInt64Number":                          "bounded to [-2**63, 2**63)",
	"storage.RealmPart.NumberToString":                    "bounded to [-9_999_999, 99_999_999]",
	"quiet.ArrayAtKernel":                                 "clamped to [0, len)",
	"datetime.modulo":                                     "bounded by maxExactInt",
	"datetime.clockFields":                                "bounded by maxExactInt",
	"datetime.daysInYear":                                 "bounded by maxExactInt",
	"datetime.WeekDay":                                    "bounded by maxExactInt",
	"datetime.yearMonth":                                  "bounded by 1<<62",
	"datetime.HourFromTime":                               "bounded by maxTime",
	"datetime.MinFromTime":                                "bounded by maxTime",
	"datetime.SecFromTime":                                "bounded by maxTime",
	"datetime.locationZone.Offset":                        "bounded by maxTime",
	"engine.ExecutionContext.Wait":                        "bounded wait timeout",
	"engine.agent.execFast":                               "guarded by numconv.InInt64Range",
	"engine.agent.exec":                                   "guarded by numconv.InInt64Range",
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
	"jstest.agentCluster.sleep":                           "test262 harness sleep ms",
}

// TestFloatToInt64Conversions checks that raw int64(<float64>) conversions outside
// internal/numconv are explicitly audited, preventing arm64 2**63 saturation bugs.
func TestFloatToInt64Conversions(t *testing.T) {
	prog := checkProgram(t, "../../...")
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
}

// pinnedGlobalSlotsUsers lists the functions that handle pending built-in globals.
var pinnedGlobalSlotsUsers = map[string]string{
	"engine.ExecutionContext.QueryOwnProperty":  "resolves pending built-in globals",
	"engine.ExecutionContext.getOwnProperty":    "resolves pending built-in globals",
	"engine.ExecutionContext.HasOwnProperty":    "checks pending built-in globals",
	"engine.ExecutionContext.getProp":           "resolves pending built-in globals on lookup",
	"engine.ExecutionContext.DeleteProp":        "clears pending built-in globals on delete",
	"engine.ExecutionContext.OwnKeys":           "includes pending built-in globals in own keys",
	"engine.ExecutionContext.PreventExtensions": "accounts for pending built-in globals",
}

// TestObjectExoticGuardBoundary restricts HasGlobalSlots to pending-global resolution.
func TestObjectExoticGuardBoundary(t *testing.T) {
	prog := checkProgram(t, "../../...")
	globalSlots := prog.function(t, "Object.HasGlobalSlots")
	usedAllow := map[string]bool{}
	for _, p := range prog.pkgs {
		if !strings.HasPrefix(p.path, modulePath) || p.path == storagePath {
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
					id, ok := n.(*ast.Ident)
					if !ok || !slices.Contains(globalSlots, used(p.info.Uses[id])) {
						return true
					}
					if pinnedGlobalSlotsUsers[owner] != "" {
						usedAllow[owner] = true
					} else {
						t.Errorf("%v: %s inspects global slots outside pending-global resolution", p.fset.Position(id.Pos()), owner)
					}
					return true
				})
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(pinnedGlobalSlotsUsers)) {
		if !usedAllow[name] {
			t.Errorf("%s needs no pinnedGlobalSlotsUsers entry", name)
		}
	}
}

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
	prog := checkProgram(t, "../../...")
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
}

// unpolledChainWalkAllowlist lists non-test functions whose loops access BoundFunc.Target,
// ProxyState.Target, Shape.Proto, or ExecutionContext.ProtoOf without directly invoking a
// polling method inside the loop body.
var unpolledChainWalkAllowlist = map[string]string{
	"engine.diagnosticFunctionName":              "bounded to limit = 1000 bytes of prefix",
	"engine.defaultHasInstanceCall.enterThrough": "replays already-polled bound targets and is bounded by maxNatives",
	"engine.agent.execFast":                      "bytecode fast path yields to exec on backedge interrupts and bounds inline OpInstanceof walk to poll.Interval",
	"storage.DiagnosticDataProperty":             "diagnostic lookup cannot panic with InterruptSignal; bounded to maxDiagnosticProtoDepth",
}

// TestChainWalkPolling checks that loops traversing BoundFunc.Target, ProxyState.Target,
// Shape.Proto, or ExecutionContext.ProtoOf invoke a cancellation polling method unless
// explicitly allowlisted with a documented bound.
func TestChainWalkPolling(t *testing.T) {
	prog := checkProgram(t, "../../...")
	chainTargets := map[types.Object]string{
		prog.field(t, "Shape", "proto"): "Shape.proto",
	}
	for _, name := range []string{
		"BoundFunc.Target",
		"ProxyState.Target",
		"Shape.Proto",
		"ExecutionContext.ProtoOf",
	} {
		for _, obj := range prog.function(t, name) {
			chainTargets[used(obj)] = name
		}
	}

	pollFuncs := map[types.Object]bool{}
	for _, name := range []string{
		"agent.Poll",
		"Poller.Poll",
		"agent.PollAt",
		"agent.PollStep",
		"Poller.PollAtIndex",
		"ExecutionContext.proxyEnter",
	} {
		for _, obj := range prog.function(t, name) {
			pollFuncs[used(obj)] = true
		}
	}
	for _, fn := range pollPacerMethods(t, prog) {
		pollFuncs[used(fn)] = true
	}

	usedAllow := map[string]bool{}
	for _, p := range prog.pkgs {
		if !strings.HasPrefix(p.path, modulePath) {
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
					var header []ast.Node
					var body *ast.BlockStmt
					switch loop := n.(type) {
					case *ast.ForStmt:
						header = []ast.Node{loop.Init, loop.Cond, loop.Post}
						body = loop.Body
					case *ast.RangeStmt:
						header = []ast.Node{loop.X}
						body = loop.Body
					default:
						return true
					}
					var walked string
					checkTarget := func(root ast.Node) {
						if root == nil || walked != "" {
							return
						}
						ast.Inspect(root, func(sub ast.Node) bool {
							if sub != root {
								switch sub.(type) {
								case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit:
									return false
								}
							}
							if id, ok := sub.(*ast.Ident); ok {
								if what := chainTargets[used(p.info.Uses[id])]; what != "" {
									walked = what
									return false
								}
							}
							return true
						})
					}
					for _, h := range header {
						checkTarget(h)
					}
					checkTarget(body)
					if walked == "" {
						return true
					}

					polled := false
					ast.Inspect(body, func(sub ast.Node) bool {
						if sub != body {
							switch sub.(type) {
							case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit:
								return false
							}
						}
						call, ok := sub.(*ast.CallExpr)
						if !ok {
							return true
						}
						var id *ast.Ident
						switch fun := ast.Unparen(call.Fun).(type) {
						case *ast.Ident:
							id = fun
						case *ast.SelectorExpr:
							id = fun.Sel
						}
						if id != nil && pollFuncs[used(p.info.Uses[id])] {
							polled = true
							return false
						}
						return true
					})
					if !polled {
						if unpolledChainWalkAllowlist[owner] != "" {
							usedAllow[owner] = true
						} else {
							t.Errorf("%v: %s loop accesses %s without polling", p.fset.Position(n.Pos()), owner, walked)
						}
					}
					return true
				})
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(unpolledChainWalkAllowlist)) {
		if !usedAllow[name] {
			t.Errorf("%s needs no unpolledChainWalkAllowlist entry", name)
		}
	}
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

	// internal/storage
	"storage.NewSharedDataBlock":                "byteLength/maxByteLength checked against MaxBufferLength (<= math.MaxInt32)",
	"storage.SharedDataBlock.byteLength":        "atomic byte length bounded by MaxBufferLength (<= math.MaxInt32)",
	"storage.Object.seek":                       "stringPos bounded by MaxStringLength (<= math.MaxInt32)",
	"storage.Object.slotRoom":                   "slot capacity bounded by existing Go slice cap (<= math.MaxInt)",
	"storage.Object.slotsSlice":                 "slot capacity bounded by existing Go slice cap (<= math.MaxInt)",
	"storage.Object.tryPackNums":                "checked o.length <= MaxPresizedElems",
	"storage.Raw.ExtendSlots":                   "slot capacity bounded by existing Go slice cap (<= math.MaxInt)",
	"storage.Raw.SlotRoom":                      "slot capacity bounded by existing Go slice cap (<= math.MaxInt)",
	"storage.Poller.TruncateElements":           "guarded by uint64(n) < uint64(len(...)) (an int)",
	"storage.RealmPart.AddIndex":                "growElems guards int64(i) < maxDenseElems (<= math.MaxInt32/16 on 32-bit)",
	"storage.RealmPart.AppendElements":          "checked int64(int(n)) == n",
	"storage.RealmPart.AppendElementsOf":        "total validated by checkedArrayLength (<= math.MaxInt)",
	"storage.ArrayBuilder.appendSlow":           "clamped to maxDenseValueSliceLen (<= math.MaxInt32/16 on 32-bit)",
	"storage.ArrayBuilder.growValueCap":         "clamped to maxDenseValueSliceLen (<= math.MaxInt32/16 on 32-bit)",
	"storage.appendValueSlow":                   "clamped to maxDenseValueSliceLen (<= math.MaxInt32/16 on 32-bit)",
	"storage.valueRoom":                         "clamped to maxDenseValueSliceLen (<= math.MaxInt32/16 on 32-bit)",
	"storage.RealmPart.ArrayCreate":             "guarded by length <= maxPresizedBoxedElems",
	"storage.RealmPart.CopyElementsSpliced":     "newLen bounded by denseSliceLimit and start+skip <= n == len(elems)",
	"storage.RealmPart.CopyElementsWithin":      "checked to, from, count against int64(o.ElemCount()) (an int)",
	"storage.RealmPart.FillElements":            "start bounded by o.ElemCount() and end by denseSliceLimit",
	"storage.RealmPart.JoinStrings":             "checked est against MaxStringLength and poll.Interval",
	"storage.RealmPart.JoinWouldOverflowFrom":   "checked start against int64(len(elems)) (an int)",
	"storage.RealmPart.NewArrayCopyOfLength":    "called only with n <= MaxInlineObjectValues (16)",
	"storage.RealmPart.SetSparseIndex":          "growElems guards int64(i) < maxDenseElems (<= math.MaxInt32/16 on 32-bit)",
	"storage.RealmPart.SpliceElements":          "checked int64(int(n)) == n and start+del <= length == o.ElemCount()",
	"storage.RealmPart.appendPackedJSONNumbers": "est capped to min(est, 65536) and maxLen (<= MaxStringLength)",
	"storage.RealmPart.densify":                 "checked end <= maxDenseElems and count <= len(keys) (an int)",
	"storage.RealmPart.joinPackedNumbers":       "checked est against MaxStringLength and poll.Interval",
	"storage.RealmPart.joinShort":               "bounded to short joined strings (<= 256 bytes)",
	"storage.TypedArray.ElementBytes":           "guarded by uint(i) < uint(n) where n is an int <= MaxBufferLength",
	"storage.TypedArray.Length":                 "byte length bounded by MaxBufferLength (<= math.MaxInt32)",
	"storage.TypedArrayGet":                     "guarded by uint(i) < uint(t.fixedLength) (an int)",
	"storage.typedArrayGetSlow":                 "guarded by uint64(i) <= math.MaxInt",
	"storage.promoteReverseFill":                "guarded by o.length <= denseArrayIndices (1024)",
	"storage.weakPrims.grow":                    "masked by uint32(len(slots)-1) where len(slots) is an int",
	"storage.weakPrims.probe":                   "masked by uint32(len(slots)-1) where len(slots) is an int",

	// internal/collection
	"collection.MaxEntries":   "bounded by the fixed table capacity of 1 << 24",
	"collection.Table.resize": "proportional share n * kind / live where kind <= live and n is an int",

	// internal/quiet
	"quiet.AdvanceStringIndex":       "checked i < int64(s.StringLength()) (<= MaxStringLength)",
	"quiet.ArrayIterator.stepShared": "guarded by i < int64(n) where n is typed array int length",
	"quiet.RegExpExecKernel":         "checked 0 <= lastIndex <= int64(s.StringLength()) (<= MaxStringLength)",
	"quiet.RegExpTestKernel":         "checked 0 <= lastIndex <= int64(s.StringLength()) (<= MaxStringLength)",
	"quiet.SplitUnmodified":          "clamped to int64(size) and AdvanceStringIndex (<= MaxStringLength + 1)",
	"quiet.StringMatchKernel":        "AdvanceStringIndex bounded by s.StringLength() (<= MaxStringLength + 1)",

	// internal/engine
	"engine.ExecutionContext.bigIntParseLimit":     "clamped to MaxBigIntBits (1 << 30)",
	"engine.ExecutionContext.NewArrayBufferObject": "checked against MaxBufferLength (<= math.MaxInt32)",
	"engine.ExecutionContext.TransferArrayBuffer":  "checked against MaxBufferLength (<= math.MaxInt32)",
	"engine.ExecutionContext.arith":                "Lsh checked against MaxBigIntBits (<= math.MaxInt32); Rsh checked <= 1<<30",
	"engine.ExecutionContext.defineOwnProperty":    "guarded by uint(k.Idx()) < uint(s.StringLength()) (an int)",
	"engine.ExecutionContext.getIndex":             "guarded by uint(i) < uint(StringLength()) (an int)",
	"engine.ExecutionContext.getOwnProperty":       "guarded by uint(k.Idx()) < uint(s.StringLength()) (an int)",
	"engine.ExecutionContext.indexString":          "guarded by i < indexStringCount",
	"engine.ExecutionContext.tailArrayLike":        "checked n <= MaxCallArgs (1<<24)",
	"engine.ExecutionContext.typedArraySet":        "guarded by uint(i) < uint(t.FixedLength()) (an int)",
	"engine.ExecutionContext.typedArraySetElement": "guarded by uint64(i) <= math.MaxInt",
	"engine.InitialArrayLikeCap":                   "clamped to [0, 1024]",
	"engine.agent.exec":                            "guarded by uint(j) < uint(o.Raw().BoxedElemCount()) (an int)",
	"engine.agent.execFast":                        "guarded by int64(length) < math.MaxInt or uint(idx) < uint(count) (an int)",
	"engine.agent.execQuiet":                       "guarded by 0 <= j < int64(v.StringLength()) (an int)",
	"engine.bigIntMagnitude":                       "splits uint64 into 32-bit big.Word halves when bits.UintSize == 32",
	"engine.compareBigFloat":                       "IEEE 754 float64 exponent bits (<= 2047)",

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
	"intl/calendar.isoDate":                     "bounded ISO date year/month/day range",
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
	"builtin.matchUnmodified":       "AdvanceStringIndex of pos <= s.StringLength() (<= MaxStringLength + 1)",
	"builtin.replaceUnmodified":     "AdvanceStringIndex of pos <= s.StringLength() (<= MaxStringLength + 1)",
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
	prog := checkProgram(t, "../../...")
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
}

// TestTemporalSlotConstructors checks that Temporal internal slot structs in internal/builtin
// are constructed only through their limit-validating make*Slots constructors, preventing new
// conversion paths from bypassing range checks.
func TestTemporalSlotConstructors(t *testing.T) {
	prog := checkProgram(t, "../../...")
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
}

// bigIntConstructorUsers lists non-test functions outside internal/storage that intentionally
// call unchecked storage BigInt constructors (NewBigInt, NewBigIntFromWords, BigIntFromInt64,
// SetBigInt64, ArithBigInt64, Value.AccumulateBigInt) instead of ExecutionContext.NewBigInt*.
// Every new BigInt fast path or construction site must verify MaxBigIntResultBits (including
// sub-64-bit limits) before being added here.
var bigIntConstructorUsers = map[string]string{
	"engine.ExecutionContext.NewBigInt":       "checked wrapper: calls CheckBigIntBits",
	"engine.ExecutionContext.NewBigIntInt64":  "checked wrapper: calls CheckBigIntBits when below MaxBigInt64Bits",
	"engine.ExecutionContext.NewBigIntUint64": "checked wrapper: calls CheckBigIntBits",
	"engine.ExecutionContext.HostBigInt":      "checked wrapper: calls CheckBigIntBits before BigIntFromInt64 or NewBigInt",
	"engine.HostBigIntValue":                  "checked wrapper: panics above MaxBigIntBits",
	"engine.ExecutionContext.makeBigIntInto":  "calls CheckBigIntBits before NewBigIntFromWords or AccumulateBigInt",
	"engine.ExecutionContext.addSubBigInts":   "calls CheckBigIntBits before NewBigInt",
	"engine.ExecutionContext.mulBigInts":      "returns 0n or calls CheckBigIntBits before NewBigInt",
	"engine.ExecutionContext.addValues":       "guarded by MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"engine.ExecutionContext.arith":           "fast path guarded by MaxBigIntResultBits >= storage.MaxBigInt64Bits; slow path checks CheckBigIntBits (div/mod do not grow magnitude)",
	"engine.ExecutionContext.negate":          "negation preserves magnitude bit length",
	"engine.ExecutionContext.bitNot":          "fast path guarded by MaxBigIntResultBits >= storage.MaxBigInt64Bits; slow path calls CheckBigIntBits",
	"engine.ExecutionContext.step":            "fast path guarded by MaxBigIntResultBits >= storage.MaxBigInt64Bits; slow path passes +/-1n to addBigInts",
	"engine.ExecutionContext.linkFunc":        "links BigInt constant literals bounded during parsing by MaxBigIntBits",
	"engine.agent.exec":                       "guarded by ag.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"engine.agent.execFast":                   "guarded by ag.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"engine.agent.execQuiet":                  "guarded by ag.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"quiet.BigIntConstructorKernel":           "guarded by q.Realm.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
}

// TestBigIntConstructorBoundary checks that direct references to unchecked storage BigInt
// constructors outside internal/storage are confined to an explicit allowlist, so new BigInt
// fast paths or built-ins cannot silently bypass MaxBigIntResultBits (including sub-64-bit limits).
func TestBigIntConstructorBoundary(t *testing.T) {
	prog := checkProgram(t, "../../...")
	var storagePkg *types.Package
	for _, p := range prog.engine {
		if p.path == storagePath {
			storagePkg = p.pkg
			break
		}
	}
	if storagePkg == nil {
		t.Fatal("internal/storage package not found")
	}

	guarded := map[types.Object]string{}
	for _, name := range []string{
		"NewBigInt",
		"NewBigIntFromWords",
		"BigIntFromInt64",
		"SetBigInt64",
		"ArithBigInt64",
	} {
		obj := storagePkg.Scope().Lookup(name)
		if obj == nil {
			t.Fatalf("storage.%s not found", name)
		}
		guarded[obj] = "storage." + name
	}
	valObj := storagePkg.Scope().Lookup("Value")
	if valObj == nil {
		t.Fatal("storage.Value not found")
	}
	accObj, _, _ := types.LookupFieldOrMethod(valObj.Type(), true, storagePkg, "AccumulateBigInt")
	if accObj == nil {
		t.Fatal("storage.Value.AccumulateBigInt not found")
	}
	guarded[accObj] = "storage.Value.AccumulateBigInt"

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
}

// boundedBulkStdlibAllowlist lists non-test functions in JS-input-facing runtime packages whose
// direct calls to bulk stdlib functions or Grow have been verified to operate on bounded inputs
// or capped chunks.
var boundedBulkStdlibAllowlist = map[string]string{
	// ekuma
	"ekuma.Realm.NewSyntheticModule":  "host-supplied synthetic module export names",
	"ekuma.VM.objectOfUnpolled":       "sorts Go map keys bounded by maxValueElements",
	"ekuma.VM.mapProperties":          "sorts Go map keys bounded by maxValueElements",
	"ekuma.VM.enterContainerUnpolled": "bounded by maxValueDepth container nesting stack",
	"ekuma.VM.enterContainer":         "bounded by maxValueDepth container nesting stack",

	// internal/storage
	"storage.ComparisonBudget.SameValueZero":         "compares at most poll.Interval bytes per call to slices.Equal",
	"storage.RealmPart.JoinStrings":                  "Grow capped to poll.Interval (64 KiB)",
	"storage.RealmPart.joinPackedNumbers":            "Grow capped to poll.Interval (64 KiB)",
	"storage.RealmPart.joinShort":                    "bounded to short joined strings (<= 256 bytes)",
	"storage.RealmPart.NewStringBuilder":             "shrink-clones oversized strings.Builder output bounded by MaxStringLength",
	"storage.RealmPart.NewConcatenatedBuilderString": "shrink-clones oversized strings.Builder output bounded by MaxStringLength",
	"storage.NewBigInt":                              "clones shrunk BigInt words bounded by MaxBigIntBits",
	"storage.RealmPart.ConcatASCIIStrings":           "exact checked output length for ASCII string concat",
	"storage.displayBigInt":                          "Rsh/Text bounded to 64 leading bits for display",
	"storage.formatStack":                            "exact sum of clipped fields bounded by MaxStringLength",
	"storage.Object.TakeDataProperties":              "clones object property slot slice",
	"storage.RealmPart.CloneOrdinaryObject":          "clones ordinary object property slot slice",
	"storage.Space.BuiltinHolders":                   "clones fixed built-in holder table",
	"storage.SortUint32":                             "sorts <= poll.Interval uint32 elements; larger slices use polled radix sort",
	"storage.Object.copySharedElems":                 "clones shared dense array elements on COW",
	"storage.Object.copySharedNums":                  "clones shared dense numeric elements on COW",
	"storage.RealmPart.appendPackedJSONNumbers":      "Grow capped to 65536 and maxLen before polled formatting loop",
	"storage.StringBuf.Grow":                         "string builder growth bounded by MaxStringLength",
	"storage.Shape.AppendEnumerableKeys":             "grows key slice by shared shape count (<= PrivateShapeThreshold)",
	"storage.Object.ReserveSlots":                    "grows object property slot slice",
	"storage.growValues":                             "grows by append only below maxDenseValueSliceLen/4 values",

	// internal/collection
	"collection.Table.trimBlocks": "shrink-clones block pointer table when <= cap/4",

	// internal/quiet (all guarded by maxRegExpKernelBytes = 64 KiB)
	"quiet.literalByteIndex":          "bounded to maxRegExpKernelBytes (64 KiB)",
	"quiet.StringReplaceKernel":       "bounded to maxRegExpKernelBytes (64 KiB)",
	"quiet.replaceOnce":               "bounded to maxRegExpKernelBytes (64 KiB)",
	"quiet.replaceLiteralRegExp":      "bounded to maxRegExpKernelBytes (64 KiB)",
	"quiet.replaceRegExp":             "bounded to maxRegExpKernelBytes (64 KiB)",
	"quiet.appendSubstitutionASCII":   "bounded to maxRegExpKernelBytes (64 KiB)",
	"quiet.substLenASCII":             "bounded to maxRegExpKernelBytes (64 KiB)",
	"quiet.replaceOnceSubst":          "bounded to maxRegExpKernelBytes (64 KiB)",
	"quiet.replaceLiteralRegExpSubst": "bounded to maxRegExpKernelBytes (64 KiB)",
	"quiet.replaceRegExpSubst":        "bounded to maxRegExpKernelBytes (64 KiB)",

	// internal/engine
	"engine.ExecutionContext.concatStringASCIIBytes":             "bounded to short ASCII byte suffix",
	"engine.ExecutionContext.concatASCIIBytesString":             "bounded to short ASCII byte prefix",
	"engine.ExecutionContext.ConcatStrings":                      "exact checked output length after polled size sum",
	"engine.joinGuard.enter":                                     "bounded by call stack recursion depth",
	"engine.ExecutionContext.CreateSyntheticModule":              "sorts host-supplied export names",
	"engine.Module.evaluationList":                               "bounded by module graph size",
	"engine.Module.asyncTransitiveDependencies":                  "slices.Contains bounded to minListedSet (16)",
	"engine.ExecutionContext.asyncModuleExecutionFulfilled":      "sorts async parent module list",
	"engine.ExecutionContext.dynamicImportAttributes":            "sorts import attributes list",
	"engine.ExecutionContext.sortIndexKeys":                      "sorts object index keys",
	"engine.ExecutionContext.regExpLiteralFor":                   "bounded to short literal cache",
	"engine.ExecutionContext.arith":                              "BigInt ops guarded by CheckBigIntBits and MaxBigIntResultBits",
	"engine.ExecutionContext.applyDecoratorsToElementDefinition": "reverses element decorator initializers (bounded by decorator syntax count)",
	"engine.ExecutionContext.growNatives":                        "grows native call frame slice capped to maxNatives",

	// internal/builtin
	"builtin.stringOption":          "slices.Contains over small fixed option list",
	"builtin.getMatchFlags":         "scans short RegExp flags string (<= 8 chars)",
	"builtin.requireGlobalRegExp":   "scans short RegExp flags string (<= 8 chars)",
	"builtin.escapeRegExpPattern":   "chunked by mapChunk (64 KiB) with Grow capped to mapChunk",
	"builtin.regExpMatchAll":        "scans short RegExp flags string (<= 8 chars)",
	"builtin.regExpSplit":           "scans short RegExp flags string (<= 8 chars)",
	"builtin.prepareRegExpEscape":   "Grow capped to mapChunk (64 KiB)",
	"builtin.padASCIIString":        "Grow capped to poll.Interval before polled writes",
	"builtin.stringHTMLNative":      "chunked by mapChunk (64 KiB)",
	"builtin.mapASCIICase":          "Grow capped to mapChunk (64 KiB)",
	"builtin.mapInChunksLimited":    "Grow capped to mapChunk (64 KiB)",
	"builtin.repeatString":          "small fast path (<= repeatChunk) or polled chunk loop",
	"builtin.validateUnit":          "slices.Contains over fixed Temporal unit list",
	"builtin.getDifferenceSettings": "slices.Contains over fixed Temporal unit list",
	"builtin.sortFirst":             "sorts bounded run (<= sortRunLength) inside polled merge sort",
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
	"builtin/intl.replaceAllPolled":       "Grow capped to caseChunk (64 KiB)",
	"builtin/intl.lithuanianDots":         "Grow capped to caseChunk (64 KiB)",
	"builtin/intl.lithuanianUndot":        "Grow capped to caseChunk (64 KiB)",
	"builtin/intl.turkicLowerI":           "Grow capped to caseChunk (64 KiB)",
	"builtin/intl.displayNamesData.of":    "guarded by length bounds (region <= 3, script == 4, currency == 3)",
	"builtin/intl.greekUpper":             "ContainsRune over tiny fixed Greek accent table",
	"builtin/intl.getOption":              "slices.Contains over small fixed option list",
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
	"intl/locale.applyAlias":                        "operates on CLDR alias replacement (bounded)",
	"intl/locale.replaceAliases":                    "operates on CLDR alias replacement (bounded)",
	"intl/locale.replacementRegion":                 "slices.Contains over small CLDR region list",
	"intl/locale.canonicalValue":                    "lowercases 2-3 char CLDR subdivision region",
	"intl/locale.Tag.Canonicalize":                  "clones Others (<= 33 singletons)",
	"intl/locale.sortKeywordsPolled":                "sorts bounded chunk (<= sortChunk) inside polled merge sort",
	"intl/locale.sortPolled":                        "sorts bounded chunk (<= sortChunk) inside polled merge sort",
	"intl/locale.localeFromConfig":                  "trims host config locale string",
	"intl/locale.regionOfSubdivision":               "uppercases 2-3 char subdivision prefix",
	"intl/locale.collationsOf":                      "sorts small CLDR collation list (<= 16 items)",
	"intl/locale.CalendarsOf":                       "slices.Contains over small CLDR calendar preference list",
	"intl/locale.Collations":                        "clones small CLDR collation list",
	"intl/locale.WeekInfoOf":                        "sorts <= 7 weekday entries",
	"intl/locale.TimeZones":                         "clones fixed IANA time zone list",
	"intl/locale.matcher.bestAvailableLocalePolled": "truncates tag to maxAvailableLen before scanning",
	"intl/locale.fromHost":                          "operates on bounded host locale env var",
	"intl/locale.CanonicalizeUValue":                "operates on bounded U-extension option value",
	"intl/locale.ResolveLocale":                     "slices.Contains over small supported extension values",

	// internal/intl/number
	"intl/number.compact.exponentForMagnitude": "counts zeros in short CLDR compact pattern",
	"intl/number.isOnlyZeros":                  "checks short CLDR compact pattern",
	"intl/number.Parse":                        "SetString bounded to maxBits = 1100 bits",
	"intl/number.Decimal.plain":                "called only for small compact/plural decimals",
	"intl/number.concatZeros":                  "small fast path (<= scanStep) or Grow capped to scanStep",
	"intl/number.toRawPrecision":               "bounded by MaximumSignificantDigits (<= 21)",
	"intl/number.toRawFixed":                   "bounded by MaximumFractionDigits (<= 100)",
	"intl/number.shiftPointForPlural":          "bounded by compact exponent shift (<= 15)",
	"intl/number.Formatter.unitPattern":        "trims short CLDR unit pattern",
	"intl/number.Transliterate":                "Grow capped to scanStep (64 KiB)",
	"intl/number.Formatter.digitParts":         "Grow capped to scanStep (64 KiB)",
	"intl/number.parsePattern":                 "scans short CLDR number pattern",
	"intl/number.parseAffix":                   "scans short CLDR number affix",
	"intl/number.codePoints":                   "counts runes in short CLDR affix parts",
	"intl/number.Formatter.formatRangeParts":   "checks short CLDR range pattern",
	"intl/number.Digits.FormatToString":        "pads bounded fraction digits (<= 100)",

	// internal/intl/plural
	"intl/plural.parseCondition": "parses fixed CLDR plural rule",
	"intl/plural.parseRelation":  "parses fixed CLDR plural rule",
	"intl/plural.indexDot":       "chunked by pollChunk (64 KiB)",
	"intl/plural.trimLeftZeros":  "chunked by pollChunk (64 KiB)",
	"intl/plural.trimRightZeros": "chunked by pollChunk (64 KiB)",

	// internal/modulegraph
	"modulegraph.Node.Exports": "sorts exports with polled comparator",

	// internal/intl/segment
	"intl/segment.Boundaries": "clones small stack buffer (len < 32)",
}

func isBulkStdlibTargetPkg(path string) bool {
	if path == modulePath {
		return true
	}
	rel, ok := strings.CutPrefix(path, modulePath+"/internal/")
	if !ok {
		return false
	}
	switch rel {
	case "engine", "quiet", "storage", "collection", "builtin", "builtin/intl", "json", "temporal", "intl", "modulegraph":
		return true
	}
	return strings.HasPrefix(rel, "intl/")
}

// TestBoundedBulkStdlibCalls checks that JS-input-facing runtime packages do not call unbounded
// O(N) stdlib functions or pre-allocating Grow methods directly without an audited bound.
func TestBoundedBulkStdlibCalls(t *testing.T) {
	prog := checkProgram(t, "../../...")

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
					if boundedBulkStdlibAllowlist[owner] != "" {
						usedAllow[owner] = true
					} else {
						t.Errorf("%v: %s calls bulk stdlib %s without allowlist", p.fset.Position(call.Pos()), owner, matched)
					}
					return true
				})
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(boundedBulkStdlibAllowlist)) {
		if !usedAllow[name] {
			t.Errorf("%s needs no boundedBulkStdlibAllowlist entry", name)
		}
	}
}

// recursivePollAllowlist lists non-test functions participating in recursive call cycles whose
// recursion depth is provably bounded without calling a cancellation poller.
var recursivePollAllowlist = map[string]string{
	"ekuma.VM.valueOfUnpolledRec":                   "context-free ValueOf bounded by maxValueDepth and maxValueElements",
	"ekuma.VM.objectOfUnpolled":                     "context-free ValueOf bounded by maxValueDepth and maxValueElements",
	"numconv.NumberToRadixString":                   "recurses at most once for negative numbers (depth <= 2)",
	"bytecode.disassemble":                          "debug bytecode disassembler",
	"bytecode.validate":                             "internal bytecode validator bounded by function nesting depth",
	"storage.FuncProto.ClearShortcuts":              "bounded by compiled function nesting depth",
	"storage.newLargeClosureObject":                 "recurses at most once when ncopied > 8 (depth <= 2)",
	"engine.ExecutionContext.invokeNative":          "bounded by maxNatives call stack limit",
	"engine.ExecutionContext.concat":                "recurses at most once via concatReversed (depth <= 2)",
	"engine.ExecutionContext.concatReversed":        "recurses at most once via concat (depth <= 2)",
	"engine.ExecutionContext.ConcatStrings":         "recurses at most once via concatReversedStrings (depth <= 2)",
	"engine.ExecutionContext.concatReversedStrings": "recurses at most once via ConcatStrings (depth <= 2)",
	"unorm.appendDecomposed":                        "bounded by Unicode canonical/compatibility decomposition depth (<= 4)",
	"intl/collate.tailoringOf":                      "bounded by CLDR locale parent inheritance chain depth (<= 5)",
	"intl/date.Formatter.name":                      "recurses at most once falling back from standalone to format (depth <= 2)",
	"jstest.Test262.new262":                         "test262 harness realm constructor",
	"jstest.mozillaShells.forDir":                   "V8/Mozilla test harness directory walk",
	"jstest.v8Realms.add":                           "V8 test harness realm manager",
	"jstest.v8Realms.change":                        "V8 test harness realm manager",
	"jstest.v8Realms.newEntry":                      "V8 test harness realm manager",
}

// TestRecursiveFunctionPolling builds the static direct call graph across all non-test functions
// in the module, finds all recursive strongly connected components (Tarjan's SCC), and verifies
// that each recursive SCC either polls for cancellation or is allowlisted with a documented bound.
func TestRecursiveFunctionPolling(t *testing.T) {
	prog := checkProgram(t, "../../...")

	pollFuncs := map[types.Object]bool{}
	for _, name := range []string{
		"agent.Poll",
		"Poller.Poll",
		"agent.PollAt",
		"agent.PollStep",
		"Poller.PollAtIndex",
		"ExecutionContext.proxyEnter",
	} {
		for _, obj := range prog.function(t, name) {
			pollFuncs[used(obj)] = true
		}
	}
	for _, fn := range pollPacerMethods(t, prog) {
		pollFuncs[used(fn)] = true
	}
	// Also recognize interface poll.Poller.Poll calls as polling.
	for _, p := range prog.pkgs {
		if p.path == modulePath+"/internal/poll" {
			if tn, ok := p.pkg.Scope().Lookup("Poller").(*types.TypeName); ok {
				if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
					for m := range iface.Methods() {
						if m.Name() == "Poll" {
							pollFuncs[used(m)] = true
						}
					}
				}
			}
			break
		}
	}
	// Also recognize parser/compiler/intl step/poll helpers.
	pollNames := map[string]bool{
		"parser.parser.step":      true,
		"parser.parser.enter":     true,
		"compiler.compiler.step":  true,
		"localetag.pacer.step":    true,
		"intl/collate.pacer.step": true,
		"intl/number.callPoll":    true,
		"numconv.callPoll":        true,
		"json.Parser.step":        true,
		"json.writer.step":        true,
		"regexp.compiler.step":    true,
		"regexp.parser.step":      true,
		"regexp.Matcher.poll":     true,
		"regexp.Matcher.step":     true,
		"ekuma.valueOfState.step": true,
	}

	type funcNode struct {
		obj   *types.Func
		owner string
		pos   string
		polls bool
		calls []*types.Func
	}
	nodes := map[*types.Func]*funcNode{}
	var order []*types.Func

	for _, p := range prog.pkgs {
		if !strings.HasPrefix(p.path, modulePath) {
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
				fobj, ok := p.info.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				owner := shortOwner(&p, fn)
				if pollNames[owner] {
					pollFuncs[fobj] = true
				}
				nodes[fobj] = &funcNode{
					obj:   fobj,
					owner: owner,
					pos:   p.fset.Position(fn.Pos()).String(),
				}
				order = append(order, fobj)
			}
		}
	}

	for _, p := range prog.pkgs {
		if !strings.HasPrefix(p.path, modulePath) {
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
				fobj, ok := p.info.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				nd := nodes[fobj]
				seenCall := map[*types.Func]bool{}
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
						} else if ident, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
							id = ident
						}
					case *ast.IndexListExpr:
						if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
							id = sel.Sel
						} else if ident, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
							id = ident
						}
					}
					if id == nil {
						return true
					}
					obj := used(p.info.Uses[id])
					if pollFuncs[obj] {
						nd.polls = true
					}
					// Calling a func() parameter or field named poll counts as polling.
					if v, ok := obj.(*types.Var); ok && v.Name() == "poll" {
						if sig, ok := v.Type().Underlying().(*types.Signature); ok && sig.Params().Len() == 0 && sig.Results().Len() == 0 {
							nd.polls = true
						}
					}
					if callee, ok := obj.(*types.Func); ok && nodes[callee] != nil {
						if !seenCall[callee] {
							seenCall[callee] = true
							nd.calls = append(nd.calls, callee)
						}
					}
					return true
				})
			}
		}
	}

	// Tarjan's strongly connected components algorithm.
	var (
		index   = 1
		indices = map[*types.Func]int{}
		lowlink = map[*types.Func]int{}
		onStack = map[*types.Func]bool{}
		stack   []*types.Func
		sccs    [][]*types.Func
	)
	var strongConnect func(v *types.Func)
	strongConnect = func(v *types.Func) {
		indices[v] = index
		lowlink[v] = index
		index++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range nodes[v].calls {
			if indices[w] == 0 {
				strongConnect(w)
				if lowlink[w] < lowlink[v] {
					lowlink[v] = lowlink[w]
				}
			} else if onStack[w] {
				if indices[w] < lowlink[v] {
					lowlink[v] = indices[w]
				}
			}
		}
		if lowlink[v] == indices[v] {
			var scc []*types.Func
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				scc = append(scc, w)
				if w == v {
					break
				}
			}
			sccs = append(sccs, scc)
		}
	}
	for _, f := range order {
		if indices[f] == 0 {
			strongConnect(f)
		}
	}

	usedAllow := map[string]bool{}
	for _, scc := range sccs {
		isRecursive := len(scc) > 1
		if len(scc) == 1 {
			if slices.Contains(nodes[scc[0]].calls, scc[0]) {
				isRecursive = true
			}
		}
		if !isRecursive {
			continue
		}
		// Check if any function in the SCC polls directly or calls a non-SCC helper that polls?
		// Keep it strict: at least one function in the SCC invokes a polling mechanism directly
		// (or calls a direct 1-hop helper that polls).
		polled := false
		for _, f := range scc {
			if nodes[f].polls {
				polled = true
				break
			}
		}
		if polled {
			continue
		}
		allAllowed := true
		for _, f := range scc {
			owner := nodes[f].owner
			if recursivePollAllowlist[owner] != "" {
				usedAllow[owner] = true
			} else {
				allAllowed = false
			}
		}
		if !allAllowed {
			var names []string
			for _, f := range scc {
				names = append(names, nodes[f].owner)
			}
			slices.Sort(names)
			t.Errorf("%s: unpolled recursive SCC: %s", nodes[scc[0]].pos, strings.Join(names, ", "))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(recursivePollAllowlist)) {
		if !usedAllow[name] {
			t.Errorf("%s needs no recursivePollAllowlist entry", name)
		}
	}
}

func isRuntimeModulePkg(path string) bool {
	if path == modulePath {
		return true
	}
	rel, ok := strings.CutPrefix(path, modulePath+"/")
	if !ok {
		return false
	}
	if rel == "cmd" || strings.HasPrefix(rel, "cmd/") || rel == "internal/jstest" || rel == "internal/icutest" {
		return false
	}
	return true
}

// verifiedBoundedRecursion lists non-test functions participating in synchronous recursive call
// cycles (not cut by a recursion-depth guard) whose Go call-stack depth has a verified bound
// (constant <= k, O(log N) halving, or AST/function depth bounded by maxDepth, never maxLinks).
var verifiedBoundedRecursion = map[string]string{
	// internal/numconv
	"numconv.mulAbs":              "divide-and-conquer Karatsuba halving operand length (O(log N) <= 32)",
	"numconv.parseBigDigits":      "divide-and-conquer base conversion halving digit count (O(log N) <= 32)",
	"numconv.approxReciprocal":    "divide-and-conquer reciprocal halving precision (O(log N) <= 32)",
	"numconv.formatBigDigits":     "divide-and-conquer base conversion halving digit count (O(log N) <= 32)",
	"numconv.NumberToRadixString": "recurses at most once for negative numbers (depth <= 2)",

	// internal/bytecode
	"bytecode.disassemble": "bounded by compiled function nesting depth (<= parser maxDepth)",
	"bytecode.validate":    "bounded by compiled function nesting depth (<= parser maxDepth)",

	// internal/regexp
	"regexp.compiler.singleChar":      "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.width":           "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.node":            "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.repeat":          "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.seq":             "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.anchoredAtStart": "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.first":           "bounded by RegExp AST depth (<= regexp parser maxDepth)",
	"regexp.compiler.appendSeq":       "bounded by RegExp AST depth (<= regexp parser maxDepth)",

	// internal/storage
	"storage.FuncProto.ClearShortcuts": "bounded by compiled function nesting depth (<= parser maxDepth)",
	"storage.newLargeClosureObject":    "recurses at most once when ncopied > 8 (depth <= 2)",

	// internal/parser (post-parse walks and fixed-precedence climbing)
	"parser.parser.parseBinary":         "precedence climbing bounded by fixed operator precedence levels (<= 12)",
	"parser.parser.appendTargetNames":   "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"parser.parser.declarePattern":      "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"parser.parser.checkBindingPattern": "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"parser.parser.toElement":           "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"parser.parser.toPattern":           "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"parser.parser.hasExpression":       "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"parser.parser.addPatternExports":   "bounded by destructuring pattern nesting depth (<= parser maxDepth)",

	// internal/compiler (iteratively unrolls BinaryExpr, LogicalExpr, and postfix maxLinks chains)
	"compiler.compiler.walk":            "iteratively unrolls BinaryExpr, LogicalExpr, and postfix chains; remaining depth <= parser maxDepth",
	"compiler.compiler.walkPostfix":     "iteratively unrolls postfix chains; remaining depth <= parser maxDepth",
	"compiler.compiler.stringValued":    "iteratively unrolls BinaryExpr chains; recurses only on CondExpr (<= parser maxDepth)",
	"compiler.compiler.patternNames":    "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"compiler.compiler.patternHasExpr":  "bounded by destructuring pattern nesting depth (<= parser maxDepth)",
	"compiler.fn.pure":                  "recurses only on UnaryExpr (<= parser maxDepth)",
	"compiler.fn.inert":                 "recurses only on UnaryExpr (<= parser maxDepth)",
	"compiler.fn.singleWrite":           "recurses only on SequenceExpr and CondExpr (<= parser maxDepth)",
	"compiler.fn.resolveSym":            "walks enclosing function scopes (<= parser maxDepth)",
	"compiler.fn.markTails":             "recurses only on CondExpr, LogicalExpr.Right, and SequenceExpr (<= parser maxDepth)",
	"compiler.fn.loopInvertible":        "iterates on left spine; recurses only on OpOr right operand (<= parser maxDepth)",
	"compiler.compiler.compileFunction": "iteratively unrolls binary/logical/postfix chains; remaining AST/function depth <= parser maxDepth",
	"compiler.fn.arrayLit":              "bounded by parser maxDepth",
	"compiler.fn.arrayPattern":          "bounded by parser maxDepth",
	"compiler.fn.assign":                "bounded by parser maxDepth",
	"compiler.fn.assignLocal":           "bounded by parser maxDepth",
	"compiler.fn.assignTarget":          "bounded by parser maxDepth",
	"compiler.fn.assignTargetBefore":    "bounded by parser maxDepth",
	"compiler.fn.binary":                "iteratively unrolls BinaryExpr chains; remaining depth <= parser maxDepth",
	"compiler.fn.binaryChain":           "iteratively unrolls BinaryExpr chains; remaining depth <= parser maxDepth",
	"compiler.fn.bindLoopVar":           "bounded by parser maxDepth",
	"compiler.fn.bindingOperand":        "bounded by parser maxDepth",
	"compiler.fn.block":                 "bounded by parser maxDepth",
	"compiler.fn.call":                  "iteratively unrolls postfix chains; remaining depth <= parser maxDepth",
	"compiler.fn.callReference":         "bounded by parser maxDepth",
	"compiler.fn.callSingle":            "bounded by parser maxDepth",
	"compiler.fn.callStep":              "bounded by parser maxDepth",
	"compiler.fn.callTarget":            "bounded by parser maxDepth",
	"compiler.fn.chainedStore":          "bounded by parser maxDepth",
	"compiler.fn.class":                 "bounded by parser maxDepth",
	"compiler.fn.closure":               "bounded by parser maxDepth",
	"compiler.fn.concatPart":            "bounded by parser maxDepth",
	"compiler.fn.condNew":               "bounded by parser maxDepth",
	"compiler.fn.declareLexical":        "bounded by parser maxDepth",
	"compiler.fn.decoratedMembers":      "bounded by parser maxDepth",
	"compiler.fn.decorator":             "bounded by parser maxDepth",
	"compiler.fn.delete":                "bounded by parser maxDepth",
	"compiler.fn.destructure":           "bounded by parser maxDepth",
	"compiler.fn.effect":                "bounded by parser maxDepth",
	"compiler.fn.elementRef":            "bounded by parser maxDepth",
	"compiler.fn.emitStringGrowth":      "bounded by parser maxDepth",
	"compiler.fn.enterScope":            "bounded by parser maxDepth",
	"compiler.fn.exportDefault":         "bounded by parser maxDepth",
	"compiler.fn.expr":                  "bounded by parser maxDepth",
	"compiler.fn.exprInto":              "bounded by parser maxDepth",
	"compiler.fn.exprNew":               "bounded by parser maxDepth",
	"compiler.fn.fieldInit":             "bounded by parser maxDepth",
	"compiler.fn.fieldValue":            "bounded by parser maxDepth",
	"compiler.fn.finishCall":            "bounded by parser maxDepth",
	"compiler.fn.finishTaggedTemplate":  "bounded by parser maxDepth",
	"compiler.fn.forAwaitOf":            "bounded by parser maxDepth",
	"compiler.fn.forIn":                 "bounded by parser maxDepth",
	"compiler.fn.forLoop":               "bounded by parser maxDepth",
	"compiler.fn.forOf":                 "bounded by parser maxDepth",
	"compiler.fn.forStmt":               "bounded by parser maxDepth",
	"compiler.fn.heldOperand":           "bounded by parser maxDepth",
	"compiler.fn.immediateOperand":      "bounded by parser maxDepth",
	"compiler.fn.importCall":            "bounded by parser maxDepth",
	"compiler.fn.jumpIfFalse":           "bounded by parser maxDepth",
	"compiler.fn.jumpIfTrue":            "bounded by parser maxDepth",
	"compiler.fn.literalJump":           "bounded by parser maxDepth",
	"compiler.fn.literalLoop":           "bounded by parser maxDepth",
	"compiler.fn.logical":               "iteratively unrolls LogicalExpr chains; remaining depth <= parser maxDepth",
	"compiler.fn.loopBack":              "bounded by parser maxDepth",
	"compiler.fn.loopBackOver":          "bounded by parser maxDepth",
	"compiler.fn.loopBody":              "bounded by parser maxDepth",
	"compiler.fn.loopEnd":               "bounded by parser maxDepth",
	"compiler.fn.loopStart":             "bounded by parser maxDepth",
	"compiler.fn.maybeNamed":            "bounded by parser maxDepth",
	"compiler.fn.member":                "iteratively unrolls postfix chains; remaining depth <= parser maxDepth",
	"compiler.fn.memberSingle":          "bounded by parser maxDepth",
	"compiler.fn.memberStep":            "bounded by parser maxDepth",
	"compiler.fn.method":                "bounded by parser maxDepth",
	"compiler.fn.methodProperty":        "bounded by parser maxDepth",
	"compiler.fn.methodReference":       "bounded by parser maxDepth",
	"compiler.fn.named":                 "bounded by parser maxDepth",
	"compiler.fn.namedByKey":            "bounded by parser maxDepth",
	"compiler.fn.newExpr":               "bounded by parser maxDepth",
	"compiler.fn.objectLit":             "bounded by parser maxDepth",
	"compiler.fn.objectLitFused":        "bounded by parser maxDepth",
	"compiler.fn.objectLitIn":           "bounded by parser maxDepth",
	"compiler.fn.objectPattern":         "bounded by parser maxDepth",
	"compiler.fn.operandBefore":         "bounded by parser maxDepth",
	"compiler.fn.optionalChain":         "iteratively unrolls postfix chains; remaining depth <= parser maxDepth",
	"compiler.fn.postfixChain":          "iteratively unrolls postfix chains; remaining depth <= parser maxDepth",
	"compiler.fn.propertyKey":           "bounded by parser maxDepth",
	"compiler.fn.sourceOperand":         "bounded by parser maxDepth",
	"compiler.fn.spreadArgs":            "bounded by parser maxDepth",
	"compiler.fn.stmt":                  "bounded by parser maxDepth",
	"compiler.fn.stmts":                 "bounded by parser maxDepth",
	"compiler.fn.storeElement":          "bounded by parser maxDepth",
	"compiler.fn.stringChain":           "iteratively unrolls BinaryExpr chains; remaining depth <= parser maxDepth",
	"compiler.fn.superCall":             "bounded by parser maxDepth",
	"compiler.fn.switchStmt":            "bounded by parser maxDepth",
	"compiler.fn.taggedTemplate":        "iteratively unrolls postfix chains; remaining depth <= parser maxDepth",
	"compiler.fn.taggedTemplateSingle":  "bounded by parser maxDepth",
	"compiler.fn.taggedTemplateStep":    "bounded by parser maxDepth",
	"compiler.fn.target":                "bounded by parser maxDepth",
	"compiler.fn.targetBefore":          "bounded by parser maxDepth",
	"compiler.fn.template":              "bounded by parser maxDepth",
	"compiler.fn.try":                   "bounded by parser maxDepth",
	"compiler.fn.unary":                 "bounded by parser maxDepth",
	"compiler.fn.update":                "bounded by parser maxDepth",
	"compiler.fn.varDecl":               "bounded by parser maxDepth",
	"compiler.fn.yield":                 "bounded by parser maxDepth",
	"compiler.fn.yieldDelegate":         "bounded by parser maxDepth",

	// internal/engine
	"engine.ExecutionContext.ToNumber":                    "recurses at most once after ToPrimitive returns a primitive (depth <= 2)",
	"engine.ExecutionContext.ToStringValue":               "recurses at most once after ToPrimitive returns a primitive (depth <= 2)",
	"engine.ExecutionContext.toStringValue":               "recurses at most once after ToPrimitive returns a primitive (depth <= 2)",
	"engine.ExecutionContext.defineMappedArgument":        "recurses at most once after updating mapped argument (depth <= 2)",
	"engine.ExecutionContext.defineOwnProperty":           "recurses at most once via defineMappedArgument (depth <= 2)",
	"engine.ExecutionContext.concat":                      "recurses at most once via concatReversed (depth <= 2)",
	"engine.ExecutionContext.concatReversed":              "recurses at most once via concat (depth <= 2)",
	"engine.ExecutionContext.ConcatStrings":               "recurses at most once via concatReversedStrings (depth <= 2)",
	"engine.ExecutionContext.concatReversedStrings":       "recurses at most once via ConcatStrings (depth <= 2)",
	"engine.ExecutionContext.linkFunc":                    "bounded by compiled function nesting depth (<= parser maxDepth)",
	"engine.ExecutionContext.OrdinaryHasInstance":         "delegates at most once to instanceOf before iterative bound unroll or pushNative (depth <= 2)",
	"engine.ExecutionContext.instanceOf":                  "delegates to iterative defaultHasInstanceCall.run or guarded Call (depth <= 2)",
	"engine.defaultHasInstanceCall.run":                   "unrolls bound chains iteratively and calls enterThrough (pushNative) before recursing",
	"engine.ExecutionContext.getIterator":                 "recurses at most once from async=true to async=false (depth <= 2)",
	"engine.ExecutionContext.getGlobal":                   "recurses at most once after materializing a pending built-in global (depth <= 2)",
	"engine.ExecutionContext.GetMethod":                   "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.GetOwnProperty":              "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.GetV":                        "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.OrdinaryToPrimitive":         "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.ResolveCapability":           "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.ToPrimitive":                 "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.ToPropertyKey":               "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.ToString":                    "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.Module.getDeferredNamespace":                  "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.evaluateModule":              "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.evaluateModuleSync":          "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.getNamed":                    "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.getOwnProperty":              "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.getProp":                     "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.innerModuleEvaluation":       "iterative DFS using explicit frame stack; resolves top-level capabilities with Undefined",
	"engine.Module.getNamespace":                          "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.namespaceExports":            "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.namespaceGet":                "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.namespaceGetOwnProperty":     "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.namespaceHas":                "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.Module.newNamespace":                          "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.resolvePromise":              "false-positive static cycle through ResolveCapability(Undefined); only reads .then on objects",
	"engine.ExecutionContext.resolveTopLevelCapabilities": "resolves top-level capability with Undefined (never reads .then)",

	"engine.ExecutionContext.asyncModuleExecutionFulfilled": "iterative ancestor traversal resolves capabilities with Undefined and calls module bodies through guarded Call",

	// internal/unorm
	"unorm.appendDecomposed": "bounded by Unicode canonical/compatibility decomposition depth (<= 4)",

	// internal/builtin
	"builtin.mergeSortBuf": "top-down merge sort halving slice length (O(log N) <= 32)",

	// internal/intl/...
	"intl/collate.tailoringOf": "bounded by CLDR locale parent inheritance chain depth (<= 5)",
	"intl/date.Formatter.name": "recurses at most once falling back from standalone to format (depth <= 2)",
}

// TestRecursiveFunctionDepthBound checks that every synchronous recursive strongly connected
// component across non-test runtime packages either passes through an explicit recursion-depth
// guard or is listed in verifiedBoundedRecursion with a documented Go-stack depth bound.
func TestRecursiveFunctionDepthBound(t *testing.T) {
	prog := checkProgram(t, "../../...")

	// Functions that directly enforce an explicit recursion-depth counter on entry.
	depthGuardBoundary := map[string]bool{
		"engine.ExecutionContext.runFrame":     true,
		"engine.ExecutionContext.invokeNative": true,
		"json.reviver.internalize":             true,
	}
	// Leaf depth-guard helpers whose direct callers enforce the counter before recursing.
	depthGuardHelpers := map[string]bool{
		"parser.parser.enter":                true,
		"regexp.parser.enter":                true,
		"engine.agent.pushFrame":             true,
		"engine.ExecutionContext.pushNative": true,
		"engine.ExecutionContext.proxyEnter": true,
		"engine.generator.resume":            true,
		"json.writer.enter":                  true,
		"ekuma.VM.enterContainer":            true,
		"ekuma.VM.enterContainerUnpolled":    true,
	}
	// Async job-queuing sinks whose callback arguments run in a later job, not on the current Go stack.
	asyncCallbackSinks := map[string]bool{
		"engine.ExecutionContext.Await":          true,
		"engine.ExecutionContext.QueueMicrotask": true,
	}

	type funcNode struct {
		obj     *types.Func
		owner   string
		pos     string
		guarded bool
		calls   []*types.Func
	}
	nodes := map[*types.Func]*funcNode{}
	helperObjs := map[*types.Func]bool{}
	asyncSinkObjs := map[*types.Func]bool{}
	seenBoundary := map[string]bool{}
	seenHelpers := map[string]bool{}
	seenAsyncSinks := map[string]bool{}
	var order []*types.Func

	for _, p := range prog.pkgs {
		if !isRuntimeModulePkg(p.path) {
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
				fobj, ok := p.info.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				owner := shortOwner(&p, fn)
				if depthGuardBoundary[owner] {
					seenBoundary[owner] = true
				}
				if depthGuardHelpers[owner] {
					helperObjs[fobj] = true
					seenHelpers[owner] = true
				}
				if asyncCallbackSinks[owner] {
					asyncSinkObjs[fobj] = true
					seenAsyncSinks[owner] = true
				}
				nodes[fobj] = &funcNode{
					obj:     fobj,
					owner:   owner,
					pos:     p.fset.Position(fn.Pos()).String(),
					guarded: depthGuardBoundary[owner],
				}
				order = append(order, fobj)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(depthGuardBoundary)) {
		if !seenBoundary[name] {
			t.Errorf("depthGuardBoundary entry %s not found", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(depthGuardHelpers)) {
		if !seenHelpers[name] {
			t.Errorf("depthGuardHelpers entry %s not found", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(asyncCallbackSinks)) {
		if !seenAsyncSinks[name] {
			t.Errorf("asyncCallbackSinks entry %s not found", name)
		}
	}

	for _, p := range prog.pkgs {
		if !isRuntimeModulePkg(p.path) {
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
				fobj, ok := p.info.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				nd := nodes[fobj]
				seenCall := map[*types.Func]bool{}
				var inspectNode func(root ast.Node)
				inspectNode = func(root ast.Node) {
					ast.Inspect(root, func(n ast.Node) bool {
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
							} else if ident, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
								id = ident
							}
						case *ast.IndexListExpr:
							if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
								id = sel.Sel
							} else if ident, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
								id = ident
							}
						}
						if id == nil {
							return true
						}
						callee, ok := used(p.info.Uses[id]).(*types.Func)
						if !ok {
							return true
						}
						if helperObjs[callee] {
							nd.guarded = true
						}
						if nodes[callee] != nil && !seenCall[callee] {
							seenCall[callee] = true
							nd.calls = append(nd.calls, callee)
						}
						if asyncSinkObjs[callee] {
							inspectNode(call.Fun)
							for _, arg := range call.Args {
								if _, isLit := ast.Unparen(arg).(*ast.FuncLit); !isLit {
									inspectNode(arg)
								}
							}
							return false
						}
						return true
					})
				}
				inspectNode(fn.Body)
			}
		}
	}

	// Tarjan's SCC on the subgraph excluding depth-guarded boundary functions.
	var (
		index   = 1
		indices = map[*types.Func]int{}
		lowlink = map[*types.Func]int{}
		onStack = map[*types.Func]bool{}
		stack   []*types.Func
		sccs    [][]*types.Func
	)
	var strongConnect func(v *types.Func)
	strongConnect = func(v *types.Func) {
		indices[v] = index
		lowlink[v] = index
		index++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range nodes[v].calls {
			if nodes[w].guarded {
				continue
			}
			if indices[w] == 0 {
				strongConnect(w)
				if lowlink[w] < lowlink[v] {
					lowlink[v] = lowlink[w]
				}
			} else if onStack[w] {
				if indices[w] < lowlink[v] {
					lowlink[v] = indices[w]
				}
			}
		}
		if lowlink[v] == indices[v] {
			var scc []*types.Func
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				scc = append(scc, w)
				if w == v {
					break
				}
			}
			sccs = append(sccs, scc)
		}
	}
	for _, f := range order {
		if nodes[f].guarded {
			continue
		}
		if indices[f] == 0 {
			strongConnect(f)
		}
	}

	usedAllow := map[string]bool{}
	for _, scc := range sccs {
		isRecursive := len(scc) > 1
		if len(scc) == 1 && slices.Contains(nodes[scc[0]].calls, scc[0]) {
			isRecursive = true
		}
		if !isRecursive {
			continue
		}
		var unallowed []string
		for _, f := range scc {
			owner := nodes[f].owner
			if verifiedBoundedRecursion[owner] != "" {
				usedAllow[owner] = true
			} else {
				unallowed = append(unallowed, owner)
			}
		}
		if len(unallowed) > 0 {
			slices.Sort(unallowed)
			t.Errorf("%s: unverified recursive SCC (not cut by a depth guard): %s", nodes[scc[0]].pos, strings.Join(unallowed, ", "))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(verifiedBoundedRecursion)) {
		if !usedAllow[name] {
			t.Errorf("%s needs no verifiedBoundedRecursion entry", name)
		}
	}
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

	// internal/bytecode
	"bytecode.BigIntConst": "validated ASCII BigInt decimal bytes",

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
	"compiler.compiler.compileEval":     "validated JS identifier UTF-8",
	"compiler.compiler.compileFunction": "validated JS identifier UTF-8",
	"compiler.compiler.compileModule":   "validated JS identifier UTF-8",
	"compiler.compiler.compileScript":   "validated JS identifier UTF-8",
	"compiler.fn.assign":                "validated JS identifier UTF-8",
	"compiler.fn.assignmentScope":       "validated JS identifier UTF-8",
	"compiler.fn.callReference":         "validated JS identifier UTF-8",
	"compiler.fn.callSingle":            "validated JS identifier UTF-8",
	"compiler.fn.checkGlobalVars":       "validated JS identifier UTF-8",
	"compiler.fn.checkTDZ":              "validated JS identifier UTF-8",
	"compiler.fn.class":                 "validated JS identifier / private name UTF-8",
	"compiler.fn.declareAnnexBGlobal":   "validated JS identifier UTF-8",
	"compiler.fn.declareLexical":        "validated JS identifier UTF-8",
	"compiler.fn.decoratedMembers":      "validated JS private name UTF-8",
	"compiler.fn.delete":                "validated JS identifier UTF-8",
	"compiler.fn.destructure":           "validated JS identifier UTF-8",
	"compiler.fn.exprInto":              "validated JS identifier UTF-8",
	"compiler.fn.fieldInit":             "validated JS private name UTF-8",
	"compiler.fn.hoistLoopUpvals":       "validated JS identifier UTF-8",
	"compiler.fn.loadStatic":            "validated JS identifier UTF-8",
	"compiler.fn.loadVarFrom":           "validated JS identifier UTF-8",
	"compiler.fn.loadTarget":            "validated JS identifier UTF-8",
	"compiler.fn.memberSingle":          "validated JS identifier UTF-8",
	"compiler.fn.memberStep":            "validated JS identifier UTF-8",
	"compiler.fn.method":                "validated JS private name UTF-8",
	"compiler.fn.methodProperty":        "validated JS identifier UTF-8",
	"compiler.fn.methodReference":       "validated JS identifier UTF-8",
	"compiler.fn.propertyKey":           "validated JS identifier UTF-8",
	"compiler.fn.resolveName":           "validated JS identifier UTF-8",
	"compiler.fn.setAnnexBGlobal":       "validated JS identifier UTF-8",
	"compiler.fn.stmt":                  "validated JS identifier UTF-8",
	"compiler.fn.storeElement":          "validated JS identifier UTF-8",
	"compiler.fn.storeEvalVar":          "validated JS identifier UTF-8",
	"compiler.fn.storeStatic":           "validated JS identifier UTF-8",
	"compiler.fn.storeTarget":           "validated JS identifier UTF-8",
	"compiler.fn.storeVarTo":            "validated JS identifier UTF-8",
	"compiler.fn.targetBefore":          "validated JS identifier UTF-8",
	"compiler.fn.update":                "validated JS identifier UTF-8",
	"compiler.fn.varDecl":               "validated JS identifier UTF-8",
	"compiler.keyName":                  "validated JS identifier UTF-8",

	// internal/regexp
	"regexp.compiler.analyze":           "single code point from wtf8.AppendRune",
	"regexp.compiler.analyzeFoldPrefix": "ASCII case-folded literal bytes",
	"regexp.compiler.analyzeNeed":       "non-surrogate scalar run encoded via wtf8.AppendRune",
	"regexp.compiler.literalRun":        "surrogate-pair-merged literal run via wtf8.AppendRune",

	// internal/storage
	"storage.dequeBuf.stringValue":                   "canonical WTF-8 deque buffer contents",
	"storage.JoinsPair":                              "3-byte boundary probes for surrogate pair check",
	"storage.Object.ExtendExclusive":                 "canonical WTF-8 exclusive string builder contents",
	"storage.Object.ExtendExclusiveJoined":           "canonical WTF-8 exclusive string builder contents",
	"storage.Object.ExtendHeadExclusive":             "reversed builder bytes stored under objReversed",
	"storage.Object.ExtendHeadExclusiveJoined":       "reversed builder bytes stored under objReversed",
	"storage.Object.Unreverse":                       "unreversed canonical WTF-8 bytes",
	"storage.Object.setBufText":                      "canonical WTF-8 backing buffer",
	"storage.RealmPart.ExtendTailASCII":              "ASCII string builder contents",
	"storage.RealmPart.HasOwnPropertyPlain":          "packed canonical WTF-8 short string bytes",
	"storage.RealmPart.IndexName":                    "ASCII uint32 index digits",
	"storage.RealmPart.NewASCIIStringBytes":          "validated ASCII bytes",
	"storage.RealmPart.NewConcatenatedBuilderString": "canonical WTF-8 concatenated builder contents",
	"storage.RealmPart.NewStringBuilder":             "canonical WTF-8 string builder contents",
	"storage.RealmPart.NewStringBytes":               "canonical WTF-8 byte slice",
	"storage.RealmPart.UnitString":                   "single code unit from wtf8.AppendRune",
	"storage.RealmPart.concatASCIIParts":             "concatenated ASCII string parts",
	"storage.RealmPart.newInlineASCIIString":         "validated ASCII string bytes",
	"storage.Space.IndexKey":                         "ASCII uint32 index digits",
	"storage.Space.ShortQueryKey":                    "packed canonical WTF-8 short string bytes",
	"storage.Value.shortStringIndex":                 "packed canonical WTF-8 short string bytes",
	"storage.formatStack":                            "canonical WTF-8 stack frames separated by ASCII",

	// internal/quiet
	"quiet.DateToStringKernel": "ASCII check on date formatting buffer",

	// internal/engine
	"engine.ExecutionContext.BigIntToString":         "ASCII radix digits from strconv.FormatInt",
	"engine.ExecutionContext.ConcatStrings":          "canonical WTF-8 short concat buffer",
	"engine.ExecutionContext.CreateDynamicFunction":  "canonical WTF-8 parameter strings joined by ASCII comma",
	"engine.ExecutionContext.RegExpFlagsString":      "ASCII regexp flags string",
	"engine.ExecutionContext.ToWellFormed":           "valid UTF-8 from wtf8.ToValidUTF8",
	"engine.ExecutionContext.concat":                 "canonical WTF-8 short concat buffer",
	"engine.ExecutionContext.concatASCIIBytesString": "canonical WTF-8 short concat buffer",
	"engine.ExecutionContext.concatStringASCIIBytes": "canonical WTF-8 short concat buffer",
	"storage.RealmPart.ExtendHeadString":             "reversed builder bytes stored under objReversed",
	"storage.RealmPart.ExtendTailString":             "canonical WTF-8 string builder contents",
	"engine.ExecutionContext.memoizedConcat":         "canonical WTF-8 memoized concat buffer",
	"storage.RealmPart.NewHeadString":                "reversed builder bytes stored under objReversed",
	"engine.ExecutionContext.newIndexString":         "ASCII uint32 index digits",
	"engine.Module.newNamespace":                     "validated module export name UTF-8",
	"storage.RealmPart.NewTailString":                "canonical WTF-8 string builder contents",
	"engine.ExecutionContext.padShort":               "single surrogate from wtf8.AppendRune",
	"engine.FunctionSourceText":                      "ASCII prefix stripped from canonical WTF-8 function name",
	"engine.agent.KeyString":                         "ASCII uint32 index digits",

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
	"builtin.calendarFieldNative":        "valid UTF-8 calendar/era/monthCode identifier",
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
	prog := checkProgram(t, "../../...")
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
	prog := checkProgram(t, "../../...")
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
		lookupMethod("internal/intl/number", "Formatter", "formatToString"):    "(*number.Formatter).formatToString",
		lookupMethod("internal/intl/number", "Formatter", "formatRange"):       "(*number.Formatter).formatRange",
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
				if sel := p.info.Selections[fun]; sel != nil {
					obj = sel.Obj()
				} else {
					obj = p.info.Uses[fun.Sel]
				}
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
}

// ownedStringAllowlist lists non-test functions that intentionally call
// RealmPart.NewOwnedString or RealmPart.newOwnedASCIIString directly on an exact-sized
// backing allocation.
var ownedStringAllowlist = map[string]string{
	"storage.RealmPart.NewBufferString":     "wtf8.Buffer.String allocates an exact-sized copy",
	"storage.RealmPart.NewASCIIStringBytes": "string([]byte) allocates an exact-sized copy",
	"storage.RealmPart.NewStringBytes":      "string([]byte) allocates an exact-sized copy",
	"storage.RealmPart.SliceString":         "wtf8.Clone allocates an exact-sized detached copy",
	"storage.RealmPart.builtString":         "shortstrings.Builder.String allocates an exact-sized copy",
	"engine.ExecutionContext.concat":        "wtf8.Concat allocates an exact-sized pair-joined copy",
	"json.Parser.parseText":                 "wtf8.Buffer.String from ScanString allocates an exact-sized copy",
	"builtin.stringRepeat":                  "repeatString allocates an exact-sized repeated string",
}

// builderStringToNewStringAllowlist lists non-test functions that intentionally pass a
// builder's .String() result to NewString / NewASCIIString after enforcing slack
// shrink-cloning and ownership marking.
var builderStringToNewStringAllowlist = map[string]string{
	"storage.RealmPart.NewStringBuilder": "centralized strings.Builder finalizer with slack shrink-cloning and ownership marking",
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
		if sel := p.info.Selections[fun]; sel != nil {
			obj = sel.Obj()
		} else {
			obj = p.info.Uses[fun.Sel]
		}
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
	prog := checkProgram(t, "../../...")
	pkgByPath := map[string]*checkedPackage{}
	for i := range prog.pkgs {
		pkgByPath[prog.pkgs[i].path] = &prog.pkgs[i]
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
		lookupMethod("internal/storage", "RealmPart", "NewOwnedString", true):      "RealmPart.NewOwnedString",
		lookupMethod("internal/storage", "RealmPart", "newOwnedASCIIString", true): "RealmPart.newOwnedASCIIString",
	}

	newStringTargets := map[types.Object]string{
		lookupMethod("internal/storage", "RealmPart", "NewString", true):           "RealmPart.NewString",
		lookupMethod("internal/storage", "RealmPart", "NewASCIIString", true):      "RealmPart.NewASCIIString",
		lookupMethod("internal/storage", "RealmPart", "NewOwnedString", true):      "RealmPart.NewOwnedString",
		lookupMethod("internal/storage", "RealmPart", "newOwnedASCIIString", true): "RealmPart.newOwnedASCIIString",
		lookupMethod("internal/quiet", "Context", "newString", false):              "quiet.Context.newString",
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
						if sel := p.info.Selections[fun]; sel != nil {
							obj = sel.Obj()
						} else {
							obj = p.info.Uses[fun.Sel]
						}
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
}

// TestContextFreeAPINoPoll proves via static call-graph reachability that exported ekuma
// functions and methods without a context.Context parameter cannot synchronously poll for
// cancellation, throw a JavaScript exception, or enter JavaScript execution.
func TestContextFreeAPINoPoll(t *testing.T) {
	prog := checkProgram(t, "../../...")

	pkgByPath := map[string]*checkedPackage{}
	for i := range prog.pkgs {
		pkgByPath[prog.pkgs[i].path] = &prog.pkgs[i]
	}

	lookupPkgFunc := func(relPkg, name string) *types.Func {
		p := pkgByPath[modulePath+"/"+relPkg]
		if p == nil {
			t.Fatalf("package %s not found", relPkg)
		}
		fn, ok := p.pkg.Scope().Lookup(name).(*types.Func)
		if !ok {
			t.Fatalf("%s.%s not found", relPkg, name)
		}
		return fn.Origin()
	}

	var pollerIfaceObj types.Object
	var pollerPollMethod *types.Func
	if pp := pkgByPath[modulePath+"/internal/poll"]; pp != nil {
		if tn, ok := pp.pkg.Scope().Lookup("Poller").(*types.TypeName); ok {
			pollerIfaceObj = tn
			if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
				for m := range iface.Methods() {
					if m.Name() == "Poll" {
						pollerPollMethod = m.Origin()
					}
				}
			}
		}
	}

	// ResumeInterruption propagates an already raised signal without observing pending requests.
	forbiddenNames := []string{
		"Poller.Poll",
		"Poller.PollAtIndex",
		"Poller.Raise",
		"agent.Poll",
		"agent.PollAt",
		"agent.PollStep",
		"agent.Throw",
		"ExecutionContext.runFrame",
		"ExecutionContext.callNative",
		"ExecutionContext.invokeNative",
		"agent.exec",
		"agent.execFast",
		"agent.InitLazyObject",
	}
	forbidden := map[*types.Func]string{}
	for _, name := range forbiddenNames {
		for _, obj := range prog.function(t, name) {
			if fn, ok := used(obj).(*types.Func); ok {
				forbidden[fn] = name
			}
		}
	}

	storedCallbackSinkNames := []string{
		"agent.SetClock",
		"agent.SetHostUnhandledRejection",
		"agent.SetHostLoadImportedModule",
		"agent.SetHostGetImportMetaProperties",
		"ExecutionContext.SetJSONParser",
	}
	storedCallbackSinks := map[*types.Func]string{}
	for _, name := range storedCallbackSinkNames {
		for _, obj := range prog.function(t, name) {
			if fn, ok := used(obj).(*types.Func); ok {
				storedCallbackSinks[fn] = name
			}
		}
	}

	isContextParam := func(typ types.Type) bool {
		named, ok := types.Unalias(typ).(*types.Named)
		return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "context" && named.Obj().Name() == "Context"
	}

	type funcNode struct {
		obj   *types.Func
		owner string
		calls []*types.Func
		seen  map[*types.Func]bool
	}
	nodes := map[*types.Func]*funcNode{}
	addEdge := func(from *funcNode, to *types.Func) {
		if to == nil || from.seen[to] {
			return
		}
		from.seen[to] = true
		from.calls = append(from.calls, to)
	}

	var concreteTypes []types.Type
	var roots []*types.Func

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !strings.HasPrefix(p.path, modulePath) {
			continue
		}
		for _, file := range p.files {
			filename := p.fset.Position(file.Pos()).Filename
			if p.isValidationFile(file) || strings.HasSuffix(filename, "_test.go") {
				continue
			}
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						ts, ok := spec.(*ast.TypeSpec)
						if !ok {
							continue
						}
						tn, ok := p.info.Defs[ts.Name].(*types.TypeName)
						if !ok {
							continue
						}
						if _, isIface := tn.Type().Underlying().(*types.Interface); !isIface {
							concreteTypes = append(concreteTypes, tn.Type())
						}
					}
				case *ast.FuncDecl:
					if d.Body == nil {
						continue
					}
					fobj, ok := p.info.Defs[d.Name].(*types.Func)
					if !ok {
						continue
					}
					fobj = fobj.Origin()
					owner := shortOwner(p, d)
					nodes[fobj] = &funcNode{
						obj:   fobj,
						owner: owner,
						seen:  map[*types.Func]bool{},
					}
					if p.path == modulePath && ast.IsExported(d.Name.Name) {
						sig := fobj.Signature()
						exportedRoot := true
						if recv := sig.Recv(); recv != nil {
							if nt := namedType(recv.Type()); nt == nil || !ast.IsExported(nt.Obj().Name()) {
								exportedRoot = false
							}
						}
						if exportedRoot {
							hasCtx := false
							for v := range sig.Params().Variables() {
								if isContextParam(v.Type()) {
									hasCtx = true
									break
								}
							}
							if !hasCtx {
								roots = append(roots, fobj)
							}
						}
					}
				}
			}
		}
	}

	if len(roots) < 50 {
		t.Fatalf("discovered only %d context-free ekuma roots, want >= 50", len(roots))
	}

	ifaceImplCache := map[*types.Func][]*types.Func{}
	ifaceImpls := func(m *types.Func) []*types.Func {
		if impls, ok := ifaceImplCache[m]; ok {
			return impls
		}
		recv := m.Signature().Recv()
		if recv == nil {
			ifaceImplCache[m] = nil
			return nil
		}
		iface, ok := recv.Type().Underlying().(*types.Interface)
		if !ok {
			ifaceImplCache[m] = nil
			return nil
		}
		var impls []*types.Func
		seenImpl := map[*types.Func]bool{}
		addCandidate := func(t types.Type) {
			if !types.Implements(t, iface) {
				return
			}
			obj, _, _ := types.LookupFieldOrMethod(t, false, m.Pkg(), m.Name())
			fn, ok := used(obj).(*types.Func)
			if !ok || nodes[fn] == nil || seenImpl[fn] {
				return
			}
			seenImpl[fn] = true
			impls = append(impls, fn)
		}
		for _, ct := range concreteTypes {
			addCandidate(ct)
			addCandidate(types.NewPointer(ct))
		}
		ifaceImplCache[m] = impls
		return impls
	}

	calleeIdent := func(expr ast.Expr) *ast.Ident {
		switch fun := ast.Unparen(expr).(type) {
		case *ast.Ident:
			return fun
		case *ast.SelectorExpr:
			return fun.Sel
		case *ast.IndexExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		case *ast.IndexListExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		}
		return nil
	}

	usedStoredSinks := map[string]bool{}

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !strings.HasPrefix(p.path, modulePath) {
			continue
		}
		for _, file := range p.files {
			filename := p.fset.Position(file.Pos()).Filename
			if p.isValidationFile(file) || strings.HasSuffix(filename, "_test.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				fobj, ok := p.info.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				nd := nodes[fobj.Origin()]
				if nd == nil {
					continue
				}
				var walk func(node ast.Node)
				walk = func(node ast.Node) {
					ast.Inspect(node, func(n ast.Node) bool {
						switch n := n.(type) {
						case *ast.CallExpr:
							if id := calleeIdent(n.Fun); id != nil {
								if callee, ok := used(p.info.Uses[id]).(*types.Func); ok {
									if sinkName := storedCallbackSinks[callee]; sinkName != "" {
										usedStoredSinks[sinkName] = true
										addEdge(nd, callee)
										// Inspect the receiver/callee expression but skip stored callback arguments.
										walk(n.Fun)
										return false
									}
								}
							}
							// Passing a concrete non-nil value to a poll.Poller parameter can invoke its Poll method.
							if pollerIfaceObj != nil && !p.info.Types[n.Fun].IsType() {
								if sig, ok := p.info.TypeOf(n.Fun).Underlying().(*types.Signature); ok {
									for idx := range min(sig.Params().Len(), len(n.Args)) {
										named, ok := types.Unalias(sig.Params().At(idx).Type()).(*types.Named)
										if !ok || named.Obj() != pollerIfaceObj {
											continue
										}
										argTV := p.info.Types[n.Args[idx]]
										if argTV.IsNil() || argTV.Type == nil {
											continue
										}
										if obj, _, _ := types.LookupFieldOrMethod(argTV.Type, true, p.pkg, "Poll"); obj != nil {
											if fn, ok := used(obj).(*types.Func); ok && fn != pollerPollMethod {
												addEdge(nd, fn)
											}
										}
									}
								}
							}
						case *ast.Ident:
							if target, ok := used(p.info.Uses[n]).(*types.Func); ok {
								if nodes[target] != nil || forbidden[target] != "" {
									addEdge(nd, target)
								}
								if target != pollerPollMethod {
									if recv := target.Signature().Recv(); recv != nil {
										if _, isIface := recv.Type().Underlying().(*types.Interface); isIface {
											for _, impl := range ifaceImpls(target) {
												addEdge(nd, impl)
											}
										}
									}
								}
							}
						}
						return true
					})
				}
				walk(fn.Body)
			}
		}
	}

	for _, name := range storedCallbackSinkNames {
		if !usedStoredSinks[name] {
			t.Errorf("%s needs no storedCallbackSinks entry", name)
		}
	}

	// Wire lazy built-in initialization hooks explicitly from ExecutionContext.initBuiltinFamily.
	lazyInitTargets := []*types.Func{
		lookupPkgFunc("internal/builtin", "Install"),
		lookupPkgFunc("internal/builtin", "initFamily"),
		lookupPkgFunc("internal/builtin/intl", "InstallNamespace"),
		lookupPkgFunc("internal/builtin/intl", "InitStringLocale"),
		lookupPkgFunc("internal/builtin/intl", "InitTemporalToLocaleString"),
	}
	for _, obj := range prog.function(t, "ExecutionContext.initBuiltinFamily") {
		if fn, ok := used(obj).(*types.Func); ok {
			nd := nodes[fn]
			if nd == nil {
				t.Fatalf("node missing for ExecutionContext.initBuiltinFamily")
			}
			for _, target := range lazyInitTargets {
				addEdge(nd, target)
			}
		}
	}

	nameOf := func(f *types.Func) string {
		if nd := nodes[f]; nd != nil {
			return nd.owner
		}
		if name := forbidden[f]; name != "" {
			return name
		}
		return f.FullName()
	}

	slices.SortFunc(roots, func(a, b *types.Func) int {
		return strings.Compare(nameOf(a), nameOf(b))
	})

	for _, root := range roots {
		parent := map[*types.Func]*types.Func{root: nil}
		queue := []*types.Func{root}
		var hit *types.Func
		for len(queue) > 0 && hit == nil {
			cur := queue[0]
			queue = queue[1:]
			if forbidden[cur] != "" {
				hit = cur
				break
			}
			nd := nodes[cur]
			if nd == nil {
				continue
			}
			for _, next := range nd.calls {
				if _, seen := parent[next]; seen {
					continue
				}
				parent[next] = cur
				if forbidden[next] != "" {
					hit = next
					break
				}
				queue = append(queue, next)
			}
		}
		if hit != nil {
			var chain []string
			for cur := hit; cur != nil; cur = parent[cur] {
				chain = append(chain, nameOf(cur))
			}
			slices.Reverse(chain)
			t.Errorf("context-free API %s reaches forbidden %s: %s", nameOf(root), forbidden[hit], strings.Join(chain, " > "))
		}
	}
}

// TestCompleteCacheMutations checks that individual fields of storage.CacheEntry and
// storage.GlobalCache are never mutated piecemeal outside CacheEntry.setInstanceShape
// (which only updates holder and next on CacheOwn) and FuncProto.CorruptCaches, and that
// every *CacheEntry / *GlobalCache dereference write assigns a complete composite literal.
func TestCompleteCacheMutations(t *testing.T) {
	prog := checkProgram(t, "../../...")
	cacheEntryType := prog.typ(t, "CacheEntry")
	globalCacheType := prog.typ(t, "GlobalCache")

	cacheFields := map[types.Object]string{}
	addStructFields := func(named *types.Named, typeName string) {
		st, ok := named.Underlying().(*types.Struct)
		if !ok {
			t.Fatalf("%s is not a struct", typeName)
		}
		for f := range st.Fields() {
			cacheFields[f] = typeName + "." + f.Name()
		}
	}
	addStructFields(cacheEntryType, "CacheEntry")
	addStructFields(globalCacheType, "GlobalCache")

	usedAllow := map[string]bool{}
	for _, p := range prog.pkgs {
		for _, file := range p.files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				owner := shortOwner(&p, fn)
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.IncDecStmt:
						if sel, ok := ast.Unparen(n.X).(*ast.SelectorExpr); ok {
							if what := cacheFields[used(p.info.Uses[sel.Sel])]; what != "" {
								t.Errorf("%v: %s mutates %s via %s (must assign a complete struct literal)", p.fset.Position(sel.Pos()), owner, what, n.Tok)
							}
						}
					case *ast.AssignStmt:
						for i, lhs := range n.Lhs {
							switch lhs := ast.Unparen(lhs).(type) {
							case *ast.SelectorExpr:
								what := cacheFields[used(p.info.Uses[lhs.Sel])]
								if what == "" {
									continue
								}
								switch owner {
								case "storage.CacheEntry.setInstanceShape":
									if what == "CacheEntry.holder" || what == "CacheEntry.next" {
										usedAllow[owner] = true
										continue
									}
								case "storage.FuncProto.CorruptCaches":
									usedAllow[owner] = true
									continue
								}
								t.Errorf("%v: %s mutates %s directly (must assign a complete struct literal)", p.fset.Position(lhs.Pos()), owner, what)
							case *ast.StarExpr:
								typ := p.info.TypeOf(lhs)
								if typ == nil || (!types.Identical(typ, cacheEntryType) && !types.Identical(typ, globalCacheType)) {
									continue
								}
								if n.Tok != token.ASSIGN || i >= len(n.Rhs) {
									t.Errorf("%v: %s writes *%s without a complete struct literal", p.fset.Position(lhs.Pos()), owner, typ)
									continue
								}
								lit, ok := ast.Unparen(n.Rhs[i]).(*ast.CompositeLit)
								if !ok || !types.Identical(p.info.TypeOf(lit), typ) {
									t.Errorf("%v: %s writes *%s with %T instead of a complete struct literal", p.fset.Position(lhs.Pos()), owner, typ, n.Rhs[i])
								}
							}
						}
					}
					return true
				})
			}
		}
	}

	for _, name := range []string{"storage.CacheEntry.setInstanceShape", "storage.FuncProto.CorruptCaches"} {
		if !usedAllow[name] {
			t.Errorf("%s needs no cache-mutation allowlist entry", name)
		}
	}
}

// TestBytecodeInstrRewriteBoundary checks that non-test code in internal/compiler and
// internal/bytecode never mutates bytecode.Instr.Op directly, requiring whole-struct
// replacement so Flags, FuseNext, and FuseCompound cannot be left stale.
func TestBytecodeInstrRewriteBoundary(t *testing.T) {
	prog := checkProgram(t, "../../...")
	var instrOpField *types.Var
	for _, p := range prog.pkgs {
		if p.path != modulePath+"/internal/bytecode" {
			continue
		}
		obj := p.pkg.Scope().Lookup("Instr")
		if obj == nil {
			t.Fatal("bytecode.Instr not found")
		}
		st, ok := obj.Type().Underlying().(*types.Struct)
		if !ok {
			t.Fatal("bytecode.Instr is not a struct")
		}
		for f := range st.Fields() {
			if f.Name() == "Op" {
				instrOpField = f
				break
			}
		}
	}
	if instrOpField == nil {
		t.Fatal("bytecode.Instr.Op not found")
	}

	for _, p := range prog.pkgs {
		if p.path != modulePath+"/internal/compiler" && p.path != modulePath+"/internal/bytecode" {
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
					as, ok := n.(*ast.AssignStmt)
					if !ok {
						return true
					}
					for _, lhs := range as.Lhs {
						sel, ok := ast.Unparen(lhs).(*ast.SelectorExpr)
						if !ok {
							continue
						}
						if used(p.info.Uses[sel.Sel]) == instrOpField {
							t.Errorf("%v: %s mutates bytecode.Instr.Op directly (must replace whole bytecode.Instr via rewriteInstr)", p.fset.Position(sel.Pos()), owner)
						}
					}
					return true
				})
			}
		}
	}
}

// TestObjectFlagShapeBoundary checks that mutations to storage.Object's flags and pinned
// fields stay confined to an explicit allowlist of internal/storage constructors and
// transition helpers, with tight per-flag allowlists for objIsProto, objNotExtensible,
// and pinnedGlobalSlots.
func TestObjectFlagShapeBoundary(t *testing.T) {
	prog := checkProgram(t, "../../...")
	flagsField := prog.field(t, "Object", "flags")
	pinnedField := prog.field(t, "Object", "pinned")

	var storagePkg *types.Package
	for _, p := range prog.pkgs {
		if p.path == storagePath {
			storagePkg = p.pkg
			break
		}
	}
	if storagePkg == nil {
		t.Fatal("internal/storage package not found")
	}
	lookupConst := func(name string) types.Object {
		obj := storagePkg.Scope().Lookup(name)
		if obj == nil {
			t.Fatalf("storage.%s not found", name)
		}
		return obj
	}
	capabilityConsts := map[types.Object]string{
		lookupConst("objIsProto"):        "objIsProto",
		lookupConst("objNotExtensible"):  "objNotExtensible",
		lookupConst("pinnedGlobalSlots"): "pinnedGlobalSlots",
	}
	capabilityAllow := map[string]map[string]bool{
		"objIsProto": {
			"storage.Space.markPrototype": true,
		},
		"objNotExtensible": {
			"storage.Object.MakeNonExtensible":   true,
			"storage.Object.SealOrFreezePlain":   true,
			"storage.RealmPart.NewTemplateArray": true,
		},
		"pinnedGlobalSlots": {
			"storage.NewGlobalObject": true,
		},
	}

	allow := map[string]bool{
		"storage.NewClosure":                                true,
		"storage.NewGlobalObject":                           true,
		"storage.NewInstance":                               true,
		"storage.NewObjectLit":                              true,
		"storage.newObjectWithStorage":                      true,
		"storage.NewSimpleInstance":                         true,
		"storage.newTailObjectWithStorage":                  true,
		"storage.Object.ExtendExclusive":                    true,
		"storage.Object.ExtendExclusiveJoined":              true,
		"storage.Object.ExtendHeadExclusive":                true,
		"storage.Object.ExtendHeadExclusiveJoined":          true,
		"storage.Object.FreezeLength":                       true,
		"storage.Object.MakeNonExtensible":                  true,
		"storage.Object.MarkExclusive":                      true,
		"storage.Object.MoveElemsTo":                        true,
		"storage.Object.SealOrFreezePlain":                  true,
		"storage.Object.Share":                              true,
		"storage.Object.StartMaterialized":                  true,
		"storage.Object.Unreverse":                          true,
		"storage.Object.appendNum":                          true,
		"storage.Object.CacheASCII":                         true,
		"storage.Object.copySharedElems":                    true,
		"storage.Object.extendExclusive":                    true,
		"storage.Object.initCombinedElemsAndSlots":          true,
		"storage.Object.leaveElems":                         true,
		"storage.Object.leaveSlots":                         true,
		"storage.Object.newTail":                            true,
		"storage.Object.packInts":                           true,
		"storage.Object.packNums":                           true,
		"storage.Object.setBoxedElems":                      true,
		"storage.Object.setSharedNums":                      true,
		"storage.Object.widenIntsToNums":                    true,
		"storage.Poller.reallocElems":                       true,
		"storage.PropertyObject.initExotic":                 true,
		"storage.PropertyObject.initFunction":               true,
		"storage.PropertyObject.initMaterializedFunction":   true,
		"storage.RealmPart.AddIndex":                        true,
		"storage.RealmPart.AddMappedElement":                true,
		"storage.RealmPart.CloneOrdinaryObject":             true,
		"storage.RealmPart.ExtendTailASCII":                 true,
		"storage.RealmPart.Materialize":                     true,
		"storage.RealmPart.NewArgumentsObject":              true,
		"storage.RealmPart.NewArrayWithRoom":                true,
		"storage.RealmPart.NewBuilderString":                true,
		"storage.RealmPart.NewMatchResultStorage":           true,
		"storage.RealmPart.NewObjectFromPropertiesUnpolled": true,
		"storage.RealmPart.NewOrdinaryObjectWithTailRoom":   true,
		"storage.RealmPart.newOwnedASCIIString":             true,
		"storage.RealmPart.NewOwnedString":                  true,
		"storage.RealmPart.NewStringBuilder":                true,
		"storage.RealmPart.NewTemplateArray":                true,
		"storage.RealmPart.ReplaceOwn":                      true,
		"storage.RealmPart.ShiftSparseElements":             true,
		"storage.RealmPart.SliceString":                     true,
		"storage.RealmPart.Substring":                       true,
		"storage.RealmPart.densify":                         true,
		"storage.RealmPart.sparsifyElems":                   true,
		"storage.RealmPart.substringASCII":                  true,
		"storage.Shape.checkExtraSlots":                     true,
		"storage.Space.EndLazy":                             true,
		"storage.Space.EndLazyPrototype":                    true,
		"storage.Space.InitMissHolder":                      true,
		"storage.Space.MarkLazyPrototype":                   true,
		"storage.Space.markPrototype":                       true,
		"storage.Value.AccumulateBigInt":                    true,
		"storage.promoteReverseFill":                        true,
		"storage.stringTable.add":                           true,
	}
	usedAllow := map[string]bool{}
	usedCap := map[string]map[string]bool{}

	for _, p := range prog.pkgs {
		for _, file := range p.files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				owner := shortOwner(&p, fn)
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					as, ok := n.(*ast.AssignStmt)
					if !ok {
						return true
					}
					for i, lhs := range as.Lhs {
						sel, ok := ast.Unparen(lhs).(*ast.SelectorExpr)
						if !ok {
							continue
						}
						obj := used(p.info.Uses[sel.Sel])
						if obj != flagsField && obj != pinnedField {
							continue
						}
						if allow[owner] {
							usedAllow[owner] = true
						} else {
							t.Errorf("%v: %s mutates Object.%s outside the storage flag/pinned boundary allowlist", p.fset.Position(sel.Pos()), owner, sel.Sel.Name)
						}
						if i < len(as.Rhs) {
							ast.Inspect(as.Rhs[i], func(rn ast.Node) bool {
								id, ok := rn.(*ast.Ident)
								if !ok {
									return true
								}
								if capName := capabilityConsts[used(p.info.Uses[id])]; capName != "" {
									if capabilityAllow[capName][owner] {
										if usedCap[capName] == nil {
											usedCap[capName] = map[string]bool{}
										}
										usedCap[capName][owner] = true
									} else {
										t.Errorf("%v: %s mutates Object.%s with %s outside its allowlist", p.fset.Position(id.Pos()), owner, sel.Sel.Name, capName)
									}
								}
								return true
							})
						}
					}
					return true
				})
			}
		}
	}

	for _, name := range slices.Sorted(maps.Keys(allow)) {
		if !usedAllow[name] {
			t.Errorf("%s needs no Object.flags/pinned allowlist entry", name)
		}
	}
	for _, capName := range slices.Sorted(maps.Keys(capabilityAllow)) {
		for _, owner := range slices.Sorted(maps.Keys(capabilityAllow[capName])) {
			if !usedCap[capName][owner] {
				t.Errorf("%s needs no %s allowlist entry", owner, capName)
			}
		}
	}
}

func pollPacerMethods(t *testing.T, prog *program) []*types.Func {
	t.Helper()
	for _, p := range prog.pkgs {
		if p.path != modulePath+"/internal/poll" {
			continue
		}
		tn, ok := p.pkg.Scope().Lookup("Pacer").(*types.TypeName)
		if !ok {
			t.Fatal("poll.Pacer not found")
		}
		named, ok := tn.Type().(*types.Named)
		if !ok {
			t.Fatal("poll.Pacer is not a named type")
		}
		var methods []*types.Func
		for m := range named.Methods() {
			if m.Name() == "Step" || m.Name() == "Steps" {
				methods = append(methods, m)
			}
		}
		if len(methods) != 2 {
			t.Fatalf("expected 2 poll.Pacer methods (Step, Steps), found %d", len(methods))
		}
		return methods
	}
	t.Fatal("internal/poll package not found")
	return nil
}

func TestHostCallbackTrampolineBoundary(t *testing.T) {
	prog := checkProgram(t, "../../...")

	var ekumaPkg *checkedPackage
	var enginePkg *checkedPackage
	for i := range prog.pkgs {
		switch prog.pkgs[i].path {
		case modulePath:
			ekumaPkg = &prog.pkgs[i]
		case modulePath + "/internal/engine":
			enginePkg = &prog.pkgs[i]
		}
	}
	if ekumaPkg == nil || enginePkg == nil {
		t.Fatalf("missing packages: ekuma=%v engine=%v", ekumaPkg != nil, enginePkg != nil)
	}

	exprObj := func(expr ast.Expr) types.Object {
		switch e := ast.Unparen(expr).(type) {
		case *ast.Ident:
			return ekumaPkg.info.Uses[e]
		case *ast.SelectorExpr:
			return ekumaPkg.info.Uses[e.Sel]
		}
		return nil
	}

	vmTypeObj, ok := ekumaPkg.pkg.Scope().Lookup("VM").(*types.TypeName)
	if !ok {
		t.Fatal("ekuma.VM not found")
	}
	vmNamed, ok := vmTypeObj.Type().(*types.Named)
	if !ok {
		t.Fatal("ekuma.VM is not a named type")
	}
	var callHostFn *types.Func
	for m := range vmNamed.Methods() {
		if m.Name() == "callHost" {
			callHostFn = m.Origin()
			break
		}
	}
	if callHostFn == nil {
		t.Fatal("(*ekuma.VM).callHost not found")
	}

	registerNativeFn, ok := enginePkg.pkg.Scope().Lookup("RegisterNative").(*types.Func)
	if !ok {
		t.Fatal("engine.RegisterNative not found")
	}
	registerNativeFn = registerNativeFn.Origin()

	funcDecls := map[*types.Func]*ast.FuncDecl{}
	for _, file := range ekumaPkg.files {
		if strings.HasSuffix(ekumaPkg.fset.Position(file.Pos()).Filename, "_test.go") {
			continue
		}
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			if fn, ok := ekumaPkg.info.Defs[fd.Name].(*types.Func); ok {
				funcDecls[fn.Origin()] = fd
			}
		}
	}

	bodyCallsCallHost := func(body *ast.BlockStmt) bool {
		found := false
		ast.Inspect(body, func(n ast.Node) bool {
			if found {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if fn, ok := used(exprObj(call.Fun)).(*types.Func); ok && fn == callHostFn {
				found = true
				return false
			}
			return true
		})
		return found
	}

	nonCallbackSetters := map[string]bool{
		"SetAgentCanSuspend":  true,
		"SetContinuationData": true,
		"SetDefaultLocale":    true,
		"SetDefaultTimeZone":  true,
	}
	usedNonCallback := map[string]bool{}
	var checkedSites int

	for _, file := range ekumaPkg.files {
		if strings.HasSuffix(ekumaPkg.fset.Position(file.Pos()).Filename, "_test.go") {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn, ok := used(exprObj(call.Fun)).(*types.Func)
			if !ok || fn.Pkg() == nil || fn.Pkg().Path() != modulePath+"/internal/engine" {
				return true
			}

			if fn == registerNativeFn {
				if len(call.Args) != 1 {
					return true
				}
				checkedSites++
				argObj, ok := used(exprObj(call.Args[0])).(*types.Func)
				if !ok {
					t.Errorf("%v: engine.RegisterNative argument must reference a named function routing through (*VM).callHost", ekumaPkg.fset.Position(call.Pos()))
					return true
				}
				fd := funcDecls[argObj]
				if fd == nil || !bodyCallsCallHost(fd.Body) {
					t.Errorf("%v: native callback %s must invoke (*VM).callHost", ekumaPkg.fset.Position(call.Pos()), argObj.Name())
				}
				return true
			}

			recv := fn.Signature().Recv()
			if recv == nil || !strings.HasPrefix(fn.Name(), "Set") {
				return true
			}
			recvNamed := namedType(recv.Type())
			if recvNamed == nil || (recvNamed.Obj().Name() != "agent" && recvNamed.Obj().Name() != "Host") {
				return true
			}
			if nonCallbackSetters[fn.Name()] {
				usedNonCallback[fn.Name()] = true
				return true
			}
			if len(call.Args) == 0 {
				return true
			}
			arg := ast.Unparen(call.Args[0])
			if id, ok := arg.(*ast.Ident); ok && id.Name == "nil" {
				return true
			}

			checkedSites++
			switch a := arg.(type) {
			case *ast.FuncLit:
				if !bodyCallsCallHost(a.Body) {
					t.Errorf("%v: %s callback literal must invoke (*VM).callHost", ekumaPkg.fset.Position(call.Pos()), fn.Name())
				}
			default:
				if argFn, ok := used(exprObj(a)).(*types.Func); ok {
					fd := funcDecls[argFn]
					if fd == nil || !bodyCallsCallHost(fd.Body) {
						t.Errorf("%v: %s callback %s must invoke (*VM).callHost", ekumaPkg.fset.Position(call.Pos()), fn.Name(), argFn.Name())
					}
					return true
				}
				paramIface, ok := fn.Signature().Params().At(0).Type().Underlying().(*types.Interface)
				if !ok || paramIface.NumMethods() == 0 {
					t.Errorf("%v: %s callback registration must route through (*VM).callHost", ekumaPkg.fset.Position(call.Pos()), fn.Name())
					return true
				}
				argType := ekumaPkg.info.TypeOf(a)
				argNamed := namedType(argType)
				if argNamed == nil {
					t.Errorf("%v: %s interface callback must be a named wrapper type routing through (*VM).callHost", ekumaPkg.fset.Position(call.Pos()), fn.Name())
					return true
				}
				for im := range paramIface.Methods() {
					sel, _, _ := types.LookupFieldOrMethod(argType, true, ekumaPkg.pkg, im.Name())
					implFn, ok := sel.(*types.Func)
					if !ok {
						t.Errorf("%v: %s wrapper %s missing method %s", ekumaPkg.fset.Position(call.Pos()), fn.Name(), argNamed.Obj().Name(), im.Name())
						continue
					}
					fd := funcDecls[implFn.Origin()]
					if fd == nil || !bodyCallsCallHost(fd.Body) {
						t.Errorf("%v: %s wrapper method %s.%s must invoke (*VM).callHost", ekumaPkg.fset.Position(call.Pos()), fn.Name(), argNamed.Obj().Name(), im.Name())
					}
				}
			}
			return true
		})
	}

	if checkedSites < 6 {
		t.Errorf("checked %d host callback registration sites, want at least 6", checkedSites)
	}
	for _, name := range slices.Sorted(maps.Keys(nonCallbackSetters)) {
		if !usedNonCallback[name] {
			t.Errorf("%s needs no non-callback setter allowlist entry", name)
		}
	}
}

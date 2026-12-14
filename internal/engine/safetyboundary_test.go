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

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/storage"
)

// TestFrameInvariantBoundary checks that dynamic scopes and generator attachments go through
// the frame methods that clear plainReturn, so fast returns never leave stale state on reused
// frame slots.
func TestFrameInvariantBoundary(t *testing.T) {
	checkAllPrograms(t, func(t *testing.T, prog *program) {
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
	})
}

// TestHostContextBoundary checks that hostContext mutations, SetContinuationData calls, and
// hasDetachedGlobal checks inside internal/engine stay confined to the unified jobEnvelope
// entry points and explicitly allowlisted boundaries.
func TestHostContextBoundary(t *testing.T) {
	checkAllPrograms(t, func(t *testing.T, prog *program) {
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
	})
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
	"storage.displayBigInt":                            "bounded to maxDisplayBigIntBits",
	"storage.IsCanonicalNumericString":                 "bounded numeric property key string",
	"quiet.isWellFormedBounded":                        "bounded to maxRegExpKernelBytes (64 KiB)",
	"quiet.findLiteral":                                "bounded to maxRegExpKernelBytes (64 KiB)",
	"engine.GoString":                                  "context-free public Go API (Value.String)",
	"engine.HostStringText":                            "context-free public Go API (NewFunction, ValueOf)",
	"engine.ExecutionContext.linkShared":               "context-free public Go API (BindScript) must run to completion without throwing InterruptSignal outside enter",
	"engine.ExecutionContext.BindModule":               "context-free public Go API (BindModule) must run to completion without throwing InterruptSignal outside enter",
	"engine.ExecutionContext.trimShortString":          "bounded to shortstrings.MaxBytes (8 bytes)",
	"engine.ExecutionContext.Wait":                     "defer cleanup forwarding waiter notification during unwind",
	"engine.ExecutionContext.suspend":                  "defer cleanup forwarding waiter notification during unwind",
	"engine.ExecutionContext.notifyWaiters":            "defer cleanup forwarding already-popped waiter notifications during unwind",
	"engine.agent.Discard":                             "host-side agent teardown with no execution context",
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
	checkAllPrograms(t, func(t *testing.T, prog *program) {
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
	})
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
	checkAllPrograms(t, func(t *testing.T, prog *program) {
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
	})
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
	checkAllPrograms(t, func(t *testing.T, prog *program) {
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
	"storage.MakeValues":                        "guarded by 0 <= n <= maxDenseValueSliceLen (<= math.MaxInt)",
	"storage.MakeValuesCap":                     "guarded by 0 <= n <= maxDenseValueSliceLen (<= math.MaxInt)",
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
	checkAllPrograms(t, func(t *testing.T, prog *program) {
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
	})
}

// boundedBulkStdlibAllowlist lists non-test functions in JS-input-facing runtime packages whose
// direct calls to bulk stdlib functions or Grow have been verified to operate on bounded inputs
// or capped chunks.
var boundedBulkStdlibAllowlist = map[string]string{
	// ekuma
	"ekuma.Realm.NewSyntheticModule":      "host-supplied synthetic module export names",
	"ekuma.VM.objectOfUnpolled":           "sorts Go map keys bounded by maxValueElements",
	"ekuma.VM.mapProperties":              "sorts Go map keys bounded by maxValueElements",
	"ekuma.VM.enterContainerUnpolled":     "bounded by maxValueDepth container nesting stack",
	"ekuma.VM.poisonRunningForeignAnyRec": "bounded by maxValueDepth container nesting stack",
	"ekuma.VM.enterContainer":             "bounded by maxValueDepth container nesting stack",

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

	// internal/datetime
	"datetime.dayFromYearBig":     "fixed-width big.Int arithmetic on finite float64 year (<= 1024 bits)",
	"datetime.makeDayLarge":       "fixed-width big.Int arithmetic on finite float64 year (<= 1024 bits)",
	"datetime.scanner.legacyWord": "guarded by sc.pos-start <= len(\"september\") (9 bytes)",
	"datetime.zoneIDs":            "runs once via sync.Once over static IANA zone tables",
	"datetime.LoadZone":           "guarded by isZoneName (<= maxZoneNameLength = 64 bytes)",
	"datetime.primaryZoneID":      "guarded by isZoneName (<= maxZoneNameLength = 64 bytes)",

	// internal/intl/segment
	"intl/segment.Boundaries": "clones small stack buffer (len < 32)",
}

var boundedBulkStdlibAllowlistNotJS = map[string]string{
	"datetime.zoneNameFromPath": "scans host TZ env var or time.Local zoneinfo path",
}

var boundedBulkStdlibAllowlistJS = map[string]string{
	"datetime.addPlatformZoneIDs": "runs once via sync.Once over host Intl.supportedValuesOf(\"timeZone\")",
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
	case "engine", "quiet", "storage", "collection", "builtin", "builtin/intl", "json", "temporal", "datetime", "intl", "modulegraph":
		return true
	}
	return strings.HasPrefix(rel, "intl/")
}

// TestBoundedBulkStdlibCalls checks that JS-input-facing runtime packages do not call unbounded
// O(N) stdlib functions or pre-allocating Grow methods directly without an audited bound.
func TestBoundedBulkStdlibCalls(t *testing.T) {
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

// recursivePollAllowlist lists non-test functions participating in recursive call cycles whose
// recursion depth is provably bounded without calling a cancellation poller.
var recursivePollAllowlist = map[string]string{
	"ekuma.VM.valueOfUnpolledRec":                   "context-free ValueOf bounded by maxValueDepth and maxValueElements",
	"ekuma.VM.objectOfUnpolled":                     "context-free ValueOf bounded by maxValueDepth and maxValueElements",
	"ekuma.VM.poisonRunningForeignAnyRec":           "context-free unusable-VM foreign poisoning bounded by maxValueDepth and maxValueElements",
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
	checkAllPrograms(t, func(t *testing.T, prog *program) {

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
			"datetime.scanner.step":   true,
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
	})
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
	"engine.ExecutionContext.ToNumber":                "recurses at most once after ToPrimitive returns a primitive (depth <= 2)",
	"engine.ExecutionContext.ToStringValue":           "recurses at most once after ToPrimitive returns a primitive (depth <= 2)",
	"engine.ExecutionContext.toStringValue":           "recurses at most once after ToPrimitive returns a primitive (depth <= 2)",
	"engine.ExecutionContext.defineMappedArgument":    "recurses at most once after updating mapped argument (depth <= 2)",
	"engine.ExecutionContext.defineOwnProperty":       "recurses at most once via defineMappedArgument (depth <= 2)",
	"engine.ExecutionContext.concat":                  "recurses at most once via concatReversed (depth <= 2)",
	"engine.ExecutionContext.concatReversed":          "recurses at most once via concat (depth <= 2)",
	"engine.ExecutionContext.ConcatStrings":           "recurses at most once via concatReversedStrings (depth <= 2)",
	"engine.ExecutionContext.concatReversedStrings":   "recurses at most once via ConcatStrings (depth <= 2)",
	"engine.ExecutionContext.linkFunc":                "bounded by compiled function nesting depth (<= parser maxDepth)",
	"engine.ExecutionContext.OrdinaryHasInstance":     "delegates at most once to instanceOf before iterative bound unroll or pushNative (depth <= 2)",
	"engine.ExecutionContext.instanceOf":              "delegates to iterative defaultHasInstanceCall.run or guarded Call (depth <= 2)",
	"engine.defaultHasInstanceCall.run":               "unrolls bound chains iteratively and calls enterThrough (pushNative) before recursing",
	"engine.ExecutionContext.getIterator":             "recurses at most once from async=true to async=false (depth <= 2)",
	"engine.ExecutionContext.getGlobal":               "recurses at most once after materializing a pending built-in global (depth <= 2)",
	"engine.ExecutionContext.GetMethod":               "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.GetOwnProperty":          "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.GetV":                    "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.OrdinaryToPrimitive":     "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.ResolveCapability":       "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.ToPrimitive":             "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.ToPropertyKey":           "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.ToString":                "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.Module.getDeferredNamespace":              "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.evaluateModule":          "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.evaluateModuleSync":      "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.getNamed":                "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.getOwnProperty":          "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.getProp":                 "false-positive static cycle through ResolveCapability(Undefined); any JS callback uses pushFrame/pushNative/proxyEnter",
	"engine.ExecutionContext.innerModuleEvaluation":   "iterative DFS using explicit frame stack; resolves top-level capabilities with Undefined",
	"engine.Module.getNamespace":                      "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.namespaceExports":        "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.namespaceGet":            "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.namespaceGetOwnProperty": "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.namespaceHas":            "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.Module.newNamespace":                      "false-positive static cycle through ResolveCapability(Undefined); innerModuleEvaluation is iterative",
	"engine.ExecutionContext.resolvePromise":          "false-positive static cycle through ResolveCapability(Undefined); only reads .then on objects",
	"engine.moduleSCC.resolve":                        "resolves top-level capability with Undefined (never reads .then)",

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
	checkAllPrograms(t, func(t *testing.T, prog *program) {

		// Functions that directly enforce an explicit recursion-depth counter on entry.
		depthGuardBoundary := map[string]bool{
			"engine.ExecutionContext.runFrame":     true,
			"engine.ExecutionContext.invokeNative": true,
			"json.reviver.internalize":             true,
			"ekuma.VM.poisonRunningForeignAnyRec":  true,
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
	"storage.Object.readReversedString":              "unreversed canonical WTF-8 bytes",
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
	})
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
	checkAllPrograms(t, func(t *testing.T, prog *program) {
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
	})
}

// TestContextFreeAPINoPoll proves via static call-graph reachability that exported ekuma
// functions and methods without a context.Context parameter cannot synchronously poll for
// cancellation, throw a JavaScript exception, or enter JavaScript execution.
func TestContextFreeAPINoPoll(t *testing.T) {
	checkAllPrograms(t, func(t *testing.T, prog *program) {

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
	})
}

// TestCompleteCacheMutations checks that individual fields of storage.CacheEntry and
// storage.GlobalCache are never mutated piecemeal outside CacheEntry.setInstanceShape
// (which only updates holder and next on CacheOwn) and FuncProto.CorruptCaches, and that
// every *CacheEntry / *GlobalCache dereference write assigns a complete composite literal.
func TestCompleteCacheMutations(t *testing.T) {
	checkAllPrograms(t, func(t *testing.T, prog *program) {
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
	})
}

// TestBytecodeInstrRewriteBoundary checks that non-test code in internal/compiler and
// internal/bytecode never mutates bytecode.Instr.Op directly, requiring whole-struct
// replacement so Flags, FuseNext, and FuseCompound cannot be left stale.
func TestBytecodeInstrRewriteBoundary(t *testing.T) {
	checkAllPrograms(t, func(t *testing.T, prog *program) {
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
	})
}

// TestObjectFlagShapeBoundary checks that mutations to storage.Object's flags and pinned
// fields stay confined to an explicit allowlist of internal/storage constructors and
// transition helpers, with tight per-flag allowlists for objIsProto, objNotExtensible,
// and pinnedGlobalSlots.
func TestObjectFlagShapeBoundary(t *testing.T) {
	checkAllPrograms(t, func(t *testing.T, prog *program) {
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
	})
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
	checkAllPrograms(t, func(t *testing.T, prog *program) {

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
	})
}

func isLoopPollingTargetPkg(path string) bool {
	if path == modulePath {
		return true
	}
	rel, ok := strings.CutPrefix(path, modulePath+"/internal/")
	if !ok {
		return false
	}
	switch rel {
	case "storage", "collection", "quiet", "engine", "builtin", "builtin/intl",
		"json", "regexp", "unorm", "numconv", "modulegraph",
		"parser", "compiler", "srcpos", "localetag", "temporal", "datetime", "intl":
		return true
	}
	return strings.HasPrefix(rel, "intl/")
}

// unpolledLoopAllowlist lists non-test functions across JS-input-facing runtime packages whose
// loops have been verified to be bounded by a constant or structural invariant without calling
// a cancellation poller directly.
var unpolledLoopAllowlist = map[string]string{
	// ekuma
	"ekuma.Realm.NewSyntheticModule":        "context-free public Go API for host module setup",
	"ekuma.Value.enter":                     "pre-execution host Go API receiver and operand validation before vm.run",
	"ekuma.VM.objectOfUnpolled":             "context-free public Go API (VM.ValueOf) bounded by maxValueElements",
	"ekuma.VM.poisonRunningForeignAnyRec":   "context-free unusable-VM foreign poisoning bounded by maxValueDepth and maxValueElements",
	"ekuma.VM.hasSliceCycle":                "iterates vm.valuePath bounded by container nesting depth limit",
	"ekuma.VM.enterSync":                    "pre-execution host Go API argument validation outside vm.run",
	"ekuma.VM.poisonRunningForeignOperands": "pre-execution host Go API argument validation outside vm.run",
	"ekuma.VM.acceptValues":                 "pre-execution host Go API argument validation outside vm.run",
	"ekuma.VM.acceptDirectOperands":         "pre-execution host Go API argument validation outside vm.run",
	"ekuma.VM.dropArgs":                     "guarded by len(dropped) <= 4",
	"ekuma.VM.AwaitJobs":                    "event wait loop delegating interruption checks to vm.e.AwaitJobs and cx.RunJobs",

	// internal/srcpos
	"srcpos.NewTable":   "backs up over at most 3 UTF-8/WTF-8 continuation bytes",
	"srcpos.lineStarts": "inner loop scans a chunk bounded by pollBytes (64 KiB); outer loop polls between chunks",

	// internal/modulegraph
	"modulegraph.Node.exportedNames": "all loops invoke local closure add which calls pacer.Steps(poller, pollStep) every iteration",

	// internal/unorm
	"unorm.BoundaryBefore":       "follows single-rune Unicode decomposition chain (fixed depth <= 4)",
	"unorm.appendDecomposed":     "iterates single-rune Unicode decomposition mapping (<= maxDecompLen = 18)",
	"unorm.normalizeRunsLimited": "inner loop iterates single-rune decomposition (<= maxDecompLen = 18); outer loop polls",
	"unorm.countingSortBlock":    "called only with blocks bounded by orderSortBlock; caller polls between blocks",
	"unorm.symMergePolled":       "unpolled inner loops are binary searches (<= 64 iterations); copy/rotate loops poll",
	"unorm.LastBoundary":         "bounded by boundaryWindow (256 bytes)",

	// internal/storage
	"storage.containsHole":                              "helper always called on slices bounded by poll.Interval or MaxInlineObjectValues",
	"storage.RealmPart.SearchElements":                  "inner loops are chunked to <= poll.Interval with r.Poll() in the outer loop",
	"storage.RealmPart.CopyElementsReversed":            "all loops guarded by n <= MaxInlineObjectValues; larger arrays use reversedPolled",
	"storage.RealmPart.SkipHoles":                       "bounded by poll.Interval per call; caller polls between calls",
	"storage.RealmPart.SkipHolesBackward":               "bounded by poll.Interval per call; caller polls between calls",
	"storage.RealmPart.NewObjectFromPropertiesUnpolled": "context-free unpolled variant used only by host Go API (VM.ValueOf)",
	"storage.ArithBigInt64":                             "int64 exponentiation by squaring, at most 63 iterations",
	"storage.writeReversed":                             "called from context-free Object.Unreverse (Value.String / ScriptError.Error)",
	"storage.sweptTable.sweep":                          "reachable from context-free VM.ValueOf; sweeps weak entries on power-of-two table growth",
	"storage.reverseBytes":                              "called only from writeReversed with a 256-byte scratch buffer",
	"storage.newSimpleCtor":                             "guarded by len(fields) <= 4",
	"storage.FuncProto.ClearShortcuts":                  "test-only helper called only from internal/engine/export_test.go",
	"storage.FuncProto.detectSimpleCtor":                "bounded by MaxInlineObjectValues fields and MaxInlineObjectValues parameter defaults",
	"storage.PropCache.Keep":                            "shifts entries in fixed-size cacheOverflow.entries array",
	"storage.FuncProto.CorruptCaches":                   "test-only helper called only from internal/engine/export_test.go",
	"storage.NewSimpleInstance":                         "iterates simpleCtor fields bounded by MaxInlineObjectValues",
	"storage.RealmPart.mergePlainData":                  "operates only on shared shapes bounded by PrivateShapeThreshold (128)",
	"storage.DiagnosticDataProperty":                    "bounded by maxDiagnosticProtoDepth (1024); runs outside script interrupt recovery",
	"storage.ResolveSimpleCtor":                         "iterates simpleCtor fields bounded by MaxInlineObjectValues",
	"storage.forwardCtor.Resolve":                       "scans fixed-size forwardCtor.entries array",
	"storage.forwardCtor.resolveSlow":                   "scans fixed-size forwardCtor.entries array",
	"storage.AppendIndexRun":                            "chunk helper called only with runs bounded by poll.Interval",
	"storage.AppendElemRun":                             "chunk helper called only with runs bounded by poll.Interval",
	"storage.appendEnumerableNames":                     "chunk helper called only with slices bounded by poll.Interval",
	"storage.RealmPart.RecordRegExpOriginals":           "realm initialization over fixed set of RegExp intrinsic properties",
	"storage.RealmPart.UnmodifiedRegExpMatcher":         "checks fixed set of RegExp intrinsic properties recorded at realm setup",
	"storage.Shape.AppendEnumerableKeys":                "private shapes poll; unpolled loops run only on shared shapes (<= PrivateShapeThreshold or fixed built-ins)",
	"storage.Shape.Lookup":                              "walks shared shape chain (<= PrivateShapeThreshold) or small slice (<= smallShapeSize)",
	"storage.Shape.sharedKeys":                          "shared shapes only (<= PrivateShapeThreshold or fixed built-in property count)",
	"storage.Shape.StringKeys":                          "private shapes poll; unpolled loops run only on shared shapes (<= PrivateShapeThreshold or fixed built-ins)",
	"storage.Shape.sharedHasEnumerableString":           "shared shapes only (<= PrivateShapeThreshold or fixed built-in property count)",
	"storage.Shape.With":                                "iterates s.small (<= smallShapeSize) and walks <= maxInstanceSlots ancestors",
	"storage.Shape.recordSamplePeak":                    "walks <= maxInstanceSlots ancestor shapes",
	"storage.Shape.without":                             "bounded by maxReadded (16)",
	"storage.Shape.privateCopyBuilt":                    "shared shapes only (<= PrivateShapeThreshold or fixed built-in property count)",
	"storage.Object.SealOrFreezePlain":                  "guarded by s.count <= poll.Interval",
	"storage.Object.compactUnpolled":                    "called only from shareShape during FinishBuiltins realm initialization",
	"storage.Space.rebuildShape":                        "unpolled loop runs only on shared shapes (<= PrivateShapeThreshold or fixed built-ins)",
	"storage.Space.FinishBuiltins":                      "realm initialization over fixed set of built-in objects",
	"storage.Object.shareShape":                         "guarded by s.count <= smallShapeSize (8) during FinishBuiltins",
	"storage.sparseIndexCache.list":                     "unpolled loop runs on addedKeys bounded by maxSparseIndexInserts (16); full rebuild polls",
	"storage.SortUint32":                                "fixed 65536-entry radix-16 bucket prefix sum; data loops poll",
	"storage.sparseIndexCache.addedKeys":                "guarded by s.count-n <= maxSparseIndexInserts (16)",
	"storage.promoteReverseFill":                        "guarded at its only call site by o.length <= denseArrayIndices (1024)",
	"storage.RealmPart.densify":                         "unpolled loop walks shared shape parent chain (<= PrivateShapeThreshold); key loop polls",
	"storage.RealmPart.StringFromCodeUnits":             "unpolled loop guarded by len(units) <= shortstrings.MaxBytes (8)",
	"storage.RealmPart.CodePointsToString":              "unpolled loop guarded by len(points) <= shortstrings.MaxBytes (8)",
	"storage.RealmPart.NumberToString":                  "bounded to <= 8 decimal digits (integers in [-9_999_999, 99_999_999])",
	"storage.storeTypedArrayNumberRun":                  "chunk helper called only from StoreTypedArrayNumbers with runs <= poll.Interval",
	"storage.storeInt32SliceToTypedArray":               "chunk helper called only from storeTypedArrayNumberRun with slices <= poll.Interval",
	"storage.storeFloat64SliceToTypedArray":             "chunk helper called only from storeTypedArrayNumberRun with slices <= poll.Interval",
	"storage.StringIndex":                               "guarded by len(s) <= 10",
	"storage.Object.tryPackNums":                        "guarded by n == packElemsThreshold or n == packObjectElemsThreshold",
	"storage.weakTableKeys.sampledLive":                 "bounded by const samples = 8",
	"storage.weakTableKeys.clear":                       "Go runtime.AddCleanup GC callback running outside JS execution",
	"storage.weakPrims.probe":                           "open-addressed hash probe over pointer-hashed weak keys at <= 50% load factor",
	"storage.weakPrims.grow":                            "only called when len(p.slots) < 2048 and p.deleted == 0",

	// internal/collection
	"collection.Table.probeNumber":      "open-addressed hash probe with per-process random seed at <= 50% load factor",
	"collection.Table.probeShortString": "open-addressed hash probe with per-process random seed at <= 50% load factor",
	"collection.Table.probeBigInt64":    "open-addressed hash probe with per-process random seed at <= 50% load factor",
	"collection.Table.scan":             "unindexed small table bounded by blockSize (128)",
	"collection.Table.reindex":          "inner open-addressed placement probe at <= 50% load factor; outer loop polls every poll.Interval",
	"collection.Table.growSlots":        "inner open-addressed placement probe at <= 50% load factor; outer loop polls every poll.Interval",
	"collection.Table.deleteSlot":       "clears trailing tombstones in one open-addressed probe cluster (seeded hash, <= 50% load)",
	"collection.Table.compact":          "guarded by t.n < poll.Interval; larger tables use copyLive which polls",

	// internal/quiet
	"quiet.replaceLiteralRegExp":      "bounded by maxRegExpKernelBytes (poll.Interval) subject and output length",
	"quiet.replaceRegExp":             "bounded by maxRegExpKernelBytes (poll.Interval) subject and output length",
	"quiet.appendSubstitutionASCII":   "bounded by maxRegExpKernelBytes (poll.Interval) template and output length",
	"quiet.substLenASCII":             "bounded by maxRegExpKernelBytes (poll.Interval) template and output length",
	"quiet.replaceLiteralRegExpSubst": "bounded by maxRegExpKernelBytes (poll.Interval) subject, template, and output length",
	"quiet.replaceRegExpSubst":        "bounded by maxRegExpKernelBytes and len(text)*len(rep) <= 4*maxRegExpKernelBytes",
	"quiet.StringMatchKernel":         "guarded by this.StringByteLength() <= maxRegExpKernelBytes (poll.Interval)",

	// internal/engine
	"engine.ExecutionContext.CreateSyntheticModule":              "host-supplied synthetic module export names (context-free API)",
	"engine.agent.dropNatives":                                   "bounded by maxNatives call stack limit",
	"engine.ExecutionContext.PutValueScratch":                    "bounded by maxValueScratchEntries (8)",
	"engine.agent.RecordStack":                                   "bounded by maxFrames and maxNatives call stack limits",
	"engine.agent.newErrorData":                                  "bounded by maxStackFrames (16), maxFrames, and maxNatives",
	"engine.agent.unwindTo":                                      "bounded by maxFrames call stack limit",
	"engine.generator.resumeAsyncFunction":                       "each iteration resumes bytecode in g.resume which polls on backedges",
	"engine.addWords":                                            "word slices bounded by bigIntInlineWords (<= 16 words)",
	"engine.compareWords":                                        "word slices bounded by bigIntInlineWords (<= 16 words)",
	"engine.subWords":                                            "word slices bounded by bigIntInlineWords (<= 16 words)",
	"engine.mulWords":                                            "word slices bounded by len(x)+len(y) <= bigIntInlineWords (<= 16 words)",
	"engine.significantWords":                                    "word slice bounded by bigIntInlineWords+1 (<= 17 words)",
	"engine.writeReversedASCIIBytes":                             "only called on formatted float bytes (<= 24) or short strings (<= shortstrings.MaxBytes)",
	"engine.ExecutionContext.ConcatStrings":                      "len(parts) bounded by maxConcatParts (64) or stringPartsOnStack (16)",
	"engine.ExecutionContext.checkConcatLength":                  "len(parts) bounded by maxConcatParts (64)",
	"engine.ExecutionContext.checkConcatLengthSlow":              "len(parts) bounded by maxConcatParts (64)",
	"engine.ExecutionContext.concatSmall":                        "len(parts) bounded by maxConcatParts (64) and total length <= MaxStackConcatBytes",
	"engine.ExecutionContext.concatReversedStrings":              "len(parts) bounded by maxConcatParts (64)",
	"engine.ExecutionContext.newBuffered":                        "len(parts) bounded by maxConcatParts (64)",
	"engine.ExecutionContext.prependStrings":                     "len(parts) bounded by maxConcatParts (64)",
	"engine.ExecutionContext.looseEquals":                        "at most 3 iterations before both operands have matching or terminal kinds",
	"engine.ExecutionContext.applyDecoratorsToElementDefinition": "calls cx.CallValue on every iteration which polls when interrupted",
	"engine.ExecutionContext.applyDecoratorsToClassDefinition":   "calls cx.CallValue on every iteration which polls when interrupted",
	"engine.agent.Discard":                                       "host-side agent teardown with no execution context",
	"engine.sweepAgentBlocks":                                    "GC cleanup goroutine with no execution context",
	"engine.sizedCache.add":                                      "evicts FIFO cache bounded by maxEntries (256)",
	"engine.generator.closeUpvals":                               "detaches generator open upvalues during completion or unwind; cannot interrupt mid-unwind",
	"engine.diagnosticFunctionName":                              "prefix length capped by const limit = 1000 (at most 167 iterations)",
	"engine.frame.leaveScopes":                                   "pops dynamic scopes of one frame during block or exception unwind",
	"engine.agent.growStack":                                     "relocates active open upvalues after geometric stack growth; cannot interrupt mid-relocation",
	"engine.agent.releaseStack":                                  "relocates active open upvalues on host exit; cannot interrupt mid-relocation",
	"engine.agent.pushFrame":                                     "copies frame parameters during call frame setup; cannot interrupt mid-setup",
	"engine.clearFrameRegs":                                      "clears frame registers during call frame setup; cannot interrupt mid-setup",
	"engine.agent.findUpval":                                     "linear tail scan only runs for at most 2*tail (8) elements before binary search",
	"engine.agent.closeUpvals":                                   "detaches stack open upvalues during frame exit or unwind; cannot interrupt mid-unwind",
	"engine.agent.unwind":                                        "unwinds frames bounded by maxFrames during exception handling; cannot interrupt mid-unwind",
	"engine.agent.execFast":                                      "bytecode dispatch loop polling on backedges; inner loops bounded by PollChunk, 16, or poll.Interval",
	"engine.agent.exec":                                          "bytecode dispatch loop polling on backedges and calls; inner loops copy frame args or unwind <= maxFrames",
	"engine.ExecutionContext.iterate":                            "calls cx.iteratorStep on every iteration which polls when interrupted",
	"engine.ExecutionContext.innermostCall":                      "scans frames bounded by maxFrames",
	"engine.ExecutionContext.activeScriptOrModule":               "scans frames and natives bounded by maxFrames and maxNatives",
	"engine.agent.callerOf":                                      "scans frames, natives, and entryFrames bounded by maxFrames and maxNatives",
	"engine.requestKey":                                          "only called after allImportAttributesSupported rejects non-type keys (<= 1 unique attribute)",
	"engine.allImportAttributesSupported":                        "returns false on the first key != \"type\" (<= 2 iterations for unique keys)",
	"engine.ExecutionContext.loadModuleGraph":                    "defer cleanup clearing loading flags on modules visited by the polled traversal",
	"engine.ExecutionContext.evaluateModule":                     "defer cleanup clearing evalStack and evalList on modules visited by the polled evaluation",
	"engine.Module.evaluationList":                               "copies at most minListedSet (16) elements when promoting slice to set",
	"engine.Module.asyncTransitiveDependencies":                  "copies at most minListedSet (16) elements when promoting slice to set",
	"engine.rejectionTracker.add":                                "only runs when promoting slice to map at len(promises) == smallRejections+1 (9)",
	"engine.rejectionTracker.remove":                             "linear scan only runs when index == nil, where len(promises) <= smallRejections (8)",
	"engine.ExecutionContext.sortIndexKeys":                      "fixed 1<<16 radix prefix-sum table; data-dependent loops already call cx.pollAt",
	"engine.agent.execQuiet":                                     "OpCheckConcat operand count bounded by maxConcatParts (64)",
	"engine.callAt":                                              "steps back over at most 2 OpExtra instructions attached to a call",
	"engine.agent.calleeName":                                    "explicitly bounded to at most 64 preceding instructions (j >= pc-64)",
	"engine.ExecutionContext.defineClassElement":                 "calls cx.Call on every iteration of Initializers and Extra which polls when interrupted",
	"engine.cellCleanups.stopAll":                                "runs on Go runtime.Cleanup goroutine after GC with no execution context",
	"engine.finalizationQueue.discard":                           "runs during agent.Discard when the VM is already unusable",

	// internal/builtin
	"builtin.moveSteps":               "exponential lookahead (run *= 8 from 256 up to MaxSafeInteger), at most 16 iterations",
	"builtin.initArrayAdditions":      "fixed 16-element literal slice of @@unscopables names during realm init",
	"builtin.mergeSortBuf":            "bounded by <= sortRunLength (65536) for Go comparators and polls via cx.Call for JS comparators",
	"builtin.insertionSort":           "only called when len(s) <= insertionSortLength (12)",
	"builtin.mergeSome":               "caller mergeRuns passes max = poll.Interval and calls cx.Poll() between chunks",
	"builtin.skipASCIIWhitespace":     "callers chunk stop - i <= decodeRun and call cx.Poll() between chunks",
	"builtin.fromBase64Run":           "caller fromBase64 chunks stop - i <= decodeRun and calls cx.Poll() between chunks",
	"builtin.fromHexRun":              "caller fromHex chunks stop - r.read <= decodeRun and calls cx.Poll() between chunks",
	"builtin.low64":                   "breaks once k*bits.UintSize >= 64 (at most 2 iterations)",
	"builtin.Install":                 "one-time realm initialization over Go-registered extension installers",
	"builtin.mapForEach":              "calls cx.Call on every iteration which polls when interrupted (t.Next also polls)",
	"builtin.setForEach":              "calls cx.Call on every iteration which polls when interrupted (t.Next also polls)",
	"builtin.dateSetNative":           "bounded by count <= 4 Date components",
	"builtin.concatHelper.step":       "calls cx.IteratorStepValue or cx.GetIteratorFromMethod on every iteration which poll when interrupted",
	"builtin.zipHelper.remainingDone": "calls cx.IteratorStep on every iteration which polls when interrupted",
	"builtin.iteratorZip":             "both loops call cx.IteratorStepValue on every iteration which polls when interrupted",
	"builtin.filterHelper.step":       "calls cx.IteratorStepValue and cx.Call on every iteration which poll when interrupted",
	"builtin.flatMapHelper.step":      "calls cx.IteratorStepValue and cx.Call on every iteration which poll when interrupted",
	"builtin.iteratorToArray":         "calls cx.IteratorStepValue on every iteration which polls when interrupted",
	"builtin.initMathProperties":      "fixed 8-element literal slice of Math constants during lazy init",
	"builtin.promiseCombinator":       "calls cx.IteratorStepValue and cx.CallValue on every iteration which poll when interrupted",
	"builtin.initRegExp":              "fixed small slices flagProps (8) and legacyStatics (15) during realm init",
	"builtin.regExpFlags":             "fixed 8-element flagProps slice",
	"builtin.regExpEscapeMethod":      "short string byte check bounded by n <= shortstrings.MaxBytes (7)",
	"builtin.fillASCIIBytes":          "doubling copy loop bounded by len(dst) <= 4096 (at most 12 iterations)",
	"builtin.unitStrings":             "caller chunks len(out) <= poll.Interval and calls cx.Poll() between chunks",
	"builtin.firstASCIICaseChange":    "outer loop polls every mapChunk (65536) bytes; inner loops bounded by mapChunk and tail <= 7",
	"builtin.mapASCIICaseBytes":       "callers chunk len(src) <= 1024 and poll every mapChunk bytes",
	"builtin.runeBoundary":            "backs up to UTF-8 rune start (at most utf8.UTFMax - 1 = 3 iterations)",
	"builtin.nextBoundary":            "doubling loop from mapChunk (1<<16) to len(s) <= MaxStringLength (at most 16 iterations)",
	"builtin.toTemporalTimeRecord":    "fixed 6-element literal slice of time fields",
	"builtin.toPartialDuration":       "fixed 10-element literal slice of duration field indices",
	"builtin.reverseFirst":            "runs inside lockedRuns which chunks to <= poll.Interval elements and polls between chunks",
	"builtin.sortFirst":               "runs inside lockedRuns (<= poll.Interval per chunk with polling); bucket scan <= 256 byte values",
	"builtin.loadElements":            "runs inside lockedRuns which chunks to <= poll.Interval elements and polls between chunks",
	"builtin.storeElements":           "runs inside lockedRuns which chunks to <= poll.Interval elements and polls between chunks",
	"builtin.copyBytesForwardRun":     "caller copyBytesForward chunks n <= poll.Interval and calls cx.Poll() between chunks",
	"builtin.storeNumberRange":        "caller storeNumberValues chunks end - start <= poll.Interval and calls cx.Poll() between chunks",
	"builtin.copyConverted":           "caller storeConverted runs inside lockedRuns (<= poll.Interval per chunk with polling)",
	"builtin.searchElements":          "caller searchRange runs inside lockedRuns (<= poll.Interval per chunk with polling)",
	"builtin.searchBits":              "caller searchElements is chunked by lockedRuns to <= poll.Interval elements",
	"builtin.fillElements":            "doubling copy loop bounded by len(b) <= poll.Interval*8 (at most 16 iterations)",
	"builtin.joinIntTypedArray":       "runs inside lockedRuns (<= poll.Interval per chunk with polling); post-live loop already calls cx.PollAt",
	"builtin.joinIntTypedArrayShort":  "caller guards total output <= 256 bytes (live <= 85, and n <= 257 when len(sep) > 0) inside lockedRuns",
	"builtin.byteSet":                 "package init helper over small ASCII constant strings (<= 80 bytes)",
	"builtin.unescapedLen":            "caller uriEncode chunks len(s) <= uriRun and calls cx.Poll() between chunks",
	"builtin.uriEncodeRun":            "caller uriEncode chunks len(s) <= uriRun with polling; inner loop bounded by utf8.UTFMax (4)",
	"builtin.uriDecodeRun":            "caller uriDecode chunks stop - i <= uriRun with polling; inner loop bounded by utf8.UTFMax (4)",
	"builtin.escapeUnits":             "caller escape chunks len(us) <= escapeRun and calls cx.Poll() between chunks",
	"builtin.unescapeRun":             "caller unescape chunks stop - i <= uriRun with polling; inner loop bounded by utf8.UTFMax (4)",

	// internal/compiler
	"compiler.fn.inLoop":            "walks control stack bounded by parser maxDepth",
	"compiler.fn.exclusiveReads":    "regs slice is capped at 64 entries and operand descriptors are fixed small per-opcode tables; CFG worklist loop polls",
	"compiler.trimBufs":             "free buffer slice length is bounded by simultaneous function nesting depth (parser maxDepth) as sibling functions reuse buffers",
	"compiler.fn.constant":          "linear scan only runs while unmapped with at most maxScanned (16) constants",
	"compiler.fn.key":               "linear scan and map promotion only run while unmapped with at most maxScanned+1 (17) keys",
	"compiler.binding.unlink":       "walks shadowed binding chain of one name with at most one entry per open enclosing scope (bounded by parser maxDepth)",
	"compiler.scope.lookup":         "walks shadowed binding chain within current function (bounded by parser maxDepth)",
	"compiler.fn.lookupLocal":       "walks shadowed binding chain within current function (bounded by parser maxDepth)",
	"compiler.fn.upvalIndex":        "walks enclosing function upvalue chain bounded by function nesting depth (parser maxDepth)",
	"compiler.fn.evalScopesAround":  "walks enclosing function parent chain bounded by parser maxDepth",
	"compiler.fn.dynDepth":          "walks enclosing function parent chain bounded by parser maxDepth",
	"compiler.fn.logical":           "every iteration calls f.expr which polls via f.c.step()",
	"compiler.fn.callSingle":        "every iteration calls f.expr which polls via f.c.step()",
	"compiler.fn.finishCall":        "register padding loop runs at most 4 iterations; argument loop calls f.exprNew (f.c.step()) on every iteration except at most one regExpArg",
	"compiler.fn.superCall":         "every iteration calls f.exprNew which polls via f.c.step()",
	"compiler.fn.newExpr":           "every iteration calls f.exprNew which polls via f.c.step()",
	"compiler.fn.objectLitFused":    "guarded by len(n.Properties) <= 4",
	"compiler.fn.unobserved":        "walks control stack bounded by parser maxDepth",
	"compiler.fn.findTarget":        "walks control stack bounded by parser maxDepth",
	"compiler.fn.exit":              "walks control stack bounded by parser maxDepth",
	"compiler.ctl.addPendingExit":   "linear scan and map promotion only run while pendingIdx is nil with at most 8 entries",
	"compiler.fn.canTailCall":       "walks control stack bounded by parser maxDepth",
	"compiler.fn.presizeNewObjects": "inner loop scans seen[:count] where seen is a fixed MaxInlineObjectValues (16) array; outer loops call f.c.step()",
	"compiler.compiler.walk":        "every AST child loop invokes local closure w(...) which calls c.walk and c.step()",

	// internal/parser
	"parser.parser.parseExpression":       "every iteration advances via p.eat which calls p.next() and polls every pollTokens",
	"parser.parser.parseObject":           "every iteration parses a property and advances via p.next() which polls every pollTokens",
	"parser.parser.parseDecorators":       "every iteration calls p.parseDecorator which advances via p.next() and polls every pollTokens",
	"parser.parser.scanNumber":            "guarded by len(text) <= 15",
	"parser.parser.scanRadix":             "guarded by len(digits)*bits <= 64",
	"parser.parser.scanString":            "inner run loop is bounded by limit <= lastPoll+pollBytes and outer loop polls every pollBytes",
	"parser.parser.parseImportAttributes": "linear duplicate check and map promotion only run while seen is nil with at most 16 attributes",
	"parser.scope.lookup":                 "linear scan only runs while s.index is nil with at most 16 names",
	"parser.scope.add":                    "map promotion only runs once at len(s.names) == 17",
	"parser.parser.declareVar":            "walks enclosing lexical scope chain bounded by parser maxDepth",
	"parser.classState.declared":          "linear scan only runs while c.index is nil with at most 16 private names",
	"parser.parser.privateDecl":           "map promotion only runs once at len(c.names) == 17",
	"parser.keptScopes":                   "slice is capped to maxFreeScopes before the loop",
	"parser.parser.parseStatementInner":   "walks active label stack bounded by parser maxDepth",
	"parser.parser.markLoopLabels":        "marks consecutive labels on one loop bounded by parser maxDepth",
	"parser.parser.parseBreakContinue":    "walks active label stack bounded by parser maxDepth",

	// internal/regexp
	"regexp.charSet.find":             "linear scan guarded by len(s) <= 8; binary search over disjoint Unicode ranges takes at most 21 iterations",
	"regexp.setOf":                    "internal helper only called on fixed small rune lists for static character sets",
	"regexp.fromTable":                "converts fixed static Go unicode.RangeTable entries",
	"regexp.buildFolds":               "one-time sync.Once initialization over fixed Unicode/UCS-2 case-folding tables",
	"regexp.foldClosure":              "iterates intersection with static Unicode case-folding table (bounded constant number of folding code points and equivalence classes of size <= 4)",
	"regexp.newClass":                 "breaks as soon as s[i+1] >= 0x80 so both loops visit at most 128 ASCII code points",
	"regexp.compiler.literalRun":      "only called from seq with len(run) capped at sourcePage",
	"regexp.markLeads":                "iterates 4 fixed UTF-8 byte-length segments and byte range lead(a)..lead(b) (<= 256)",
	"regexp.Matcher.skip":             "guarded by len(s)-pos <= scanChunk (longer inputs delegate to polled skipLong)",
	"regexp.Matcher.skipLong":         "inner loops are chunked to stop <= pos+scanChunk and outer loop calls m.poll()",
	"regexp.countUnits":               "only called from countUnitsPolled on slices of length <= scanChunk",
	"regexp.Matcher.results":          "guarded by n <= pollInterval (larger capture arrays delegate to polled resultsSlow)",
	"regexp.Matcher.prev":             "steps backward over UTF-8 continuation bytes (at most 3 iterations)",
	"regexp.starASCIIScan":            "only called when limit-pos <= scanChunk",
	"regexp.Matcher.star":             "only called when len(s)-pos <= scanChunk and repetition bounds <= scanChunk",
	"regexp.parser.lookingAt":         "only called with 2-byte operators (&& and --)",
	"regexp.mightBothParticipate":     "compares disjunction paths whose length is bounded by regexp parser maxDepth",
	"regexp.parser.parseModifiers":    "accepts only distinct flags from {i, m, s} (at most 3 iterations per loop)",
	"regexp.parser.hex":               "only called with fixed digit count n <= 4",
	"regexp.generalCategory":          "iterates fixed 5-element slice of Control subcategories",
	"regexp.script":                   "iterates fixed static unicode.Scripts map",
	"regexp.lookupStringPropertyData": "cached per (name, folded) over the fixed set of 7 Unicode properties of strings",
	"regexp.computeStringProperty":    "cached over the fixed set of 7 Unicode properties of strings",
	"regexp.ParseFlags":               "rejects invalid or duplicate flags from the 8-letter flag set (at most 8 iterations)",

	// internal/numconv
	"numconv.PowBitLen":           "reads at most the top 3 words (k := max(0, len(w)-3))",
	"numconv.reciprocal":          "adjusts Newton approximation whose error is bounded by a small constant number of units",
	"numconv.quoRemRecip":         "adjusts reciprocal quotient estimate whose error is at most 2 units",
	"numconv.ParseBigInt":         "decimal loop is guarded by len(s) <= 18",
	"numconv.parseBigDigits":      "finds power-of-two split shift k where parseLeafDigits<<(k+1) < len(s) (<= 63 iterations)",
	"numconv.formatPow2Digits":    "zero-pads within one fixed-size chunk of at most width <= formatLeafBits; outer loop polls",
	"numconv.formatBigDigits":     "grows recips table to length k+1 where k <= 63 (logarithmic in bit length)",
	"numconv.appendHalfUp":        "carry propagation over formatted IEEE 754 float64 digits bounded by NumberFormatBufSize",
	"numconv.precisionFixed":      "writes at most 6 leading zeros for fixed-notation exponent e >= -6",
	"numconv.exponent":            "parses IEEE 754 float64 decimal exponent (at most 3 digits)",
	"numconv.fixExponent":         "skips leading zeros in IEEE 754 float64 decimal exponent (at most 2 digits)",
	"numconv.ParseRadixDigits":    "breaks once n > (1<<53)/radix (at most 54 iterations)",
	"numconv.parseClingerFast":    "guarded by len(str) <= 32 and mantissa <= MaxSafeInteger",
	"numconv.formatPow2Radix":     "formats IEEE 754 float64 mantissa (<= 53 bits) and exponent in [-1074, 1023]",
	"numconv.formatSmallRadix":    "bounded by fixed fracBuf[96] and uint64 integer part < 2^53",
	"numconv.shortestRadixDigits": "refines IEEE 754 float64 radix grid starting near ulpExponent (bounded small constant iterations)",
	"numconv.ParseSmallBigInt":    "guarded by len(str) <= poll.Interval and digit count <= 18",
	"numconv.stripTrailingZeros":  "divides uint64 by 10^8 per iteration (at most 2 iterations)",
	"numconv.formatDigitsU64":     "divides uint64 by 10^8 per iteration (at most 2 iterations)",
	"numconv.skipRadixDigits":     "inner loop is chunked to scanStep and outer loop polls",
	"numconv.skipZeros":           "inner loop is chunked to scanStep and outer loop polls",
	"numconv.ParseDecimal":        "significant digits loop is capped at maxDecimalDigits (780); exponent loop multiplies by 10 until limit (at most 19 int64 digits)",

	// internal/json
	"json.skipSpace":               "inner loop is chunked to scanStep and outer loop polls",
	"json.scanLiteral":             "word is a JSON keyword literal (true, false, null; len <= 5)",
	"json.scanNumber":              "inline integer digit loop is capped at digits < 15; longer runs delegate to polled skipDigits",
	"json.skipDigits":              "inner loop is chunked to scanStep and outer loop polls",
	"json.scanString":              "inner loop is chunked to scanStep and outer loop polls",
	"json.appendEscaped":           "only called on chunks of length <= quoteChunk (storage.PollChunk/8)",
	"json.record.entry":            "linear scan only runs when r.index is nil, which holds at most 16 keys",
	"json.Parser.close":            "linear deduplication branch only runs when len(keys) <= 16",
	"json.reviver.internalize":     "every iteration recurses into r.internalize which calls cx.PollStep() on entry",
	"json.cacheAt":                 "index is bounded by nesting depth <= maxDepth or cacheIdx < maxRetainedScratch",
	"json.writer.appendQuote":      "processes quoteChunk bytes per iteration and calls w.pollOutput() which polls every storage.PollChunk bytes",
	"json.writer.serialize":        "raw JSON loop copies storage.PollChunk bytes per iteration and calls w.pollOutput()",
	"json.writer.enter":            "linear cycle scan and stackSet migration only run while !useStackSet with len(w.stack) <= stackSetThreshold+1 (129)",
	"json.writer.newline":          "indentation depth n is bounded by JSON nesting maxDepth",
	"json.writer.reverseBytes":     "inner loop is chunked to storage.PollChunk/2 and outer loop calls w.cx.Poll()",
	"json.writer.appendPrimitives": "inner byte scan only runs on packed strings of length <= shortstrings.MaxBytes (15)",

	// internal/temporal
	"temporal.CalendarDateUntil":                             "year adjustment runs at most 2 iterations from two.Year-one.Year-sign and month adjustment runs at most 12 iterations",
	"temporal.differenceZonedDateTime":                       "correction runs from 0 or 1 up to maxCorrection <= 2 (at most 3 iterations)",
	"temporal.bubbleRelativeDuration":                        "iterates over at most 4 calendar date units (Year, Month, Week, Day)",
	"temporal.InterpretISODateTimeOffset":                    "possible instants for one local date-time has at most 2 entries",
	"temporal.appendPad":                                     "only called with fixed small width (2 or 6)",
	"temporal.appendFractionalSeconds":                       "strips trailing zeros from at most 9 fractional nanosecond digits",
	"temporal.clipArgs":                                      "iterates fixed small format args and backs up at most 3 UTF-8 continuation bytes",
	"temporal.pow10":                                         "only called with n = 9 - digits (0 <= n <= 9)",
	"temporal.scanner.digits":                                "only called with fixed ISO field widths n in {2, 4, 6}",
	"temporal.scanner.fraction":                              "capped at p.i-start < 9 fractional digits",
	"temporal.ParseISODateTime":                              "iterates fixed small grammar goal list (at most 5 goals)",
	"temporal.ParseTemporalDurationString":                   "iterates fixed dateDesignators (4) and timeDesignators (3) with strictly advancing index; digit scanning polls",
	"temporal.TimeZone.possibleEpochNanoseconds":             "validates instants for one local date-time (bounded by transitions within +-24h in tzdb)",
	"temporal.TimeZone.namedEpochNanoseconds":                "scans IANA tzdb transitions within a 48-hour window around one local date-time",
	"temporal.TimeZone.disambiguatePossibleEpochNanoseconds": "shifts past consecutive DST gaps in IANA tzdb",
	"temporal.TimeZone.gapTransition":                        "scans IANA tzdb transitions within a 48-hour window around one local date-time",

	// internal/localetag
	"localetag.isAlpha":               "unexported helper only called on validated subtags of length <= 8",
	"localetag.isDigit":               "unexported helper only called on validated subtags of length <= 3",
	"localetag.isAlphanum":            "unexported helper only called on validated subtags of length <= 8",
	"localetag.lowerPolled":           "unpolled branch is guarded by len(s) <= pollStep (when poller != nil) and chunked loop processes <= pollStep bytes per outer poll",
	"localetag.IsType":                "inner subtag scan is capped at end-start <= 8 and outer loop polls via p.Steps",
	"localetag.subtagScanner.advance": "subtag scan fails once i-start >= 8 so both loops run at most 8 iterations",
	"localetag.HasDuplicate":          "map initialization loop only runs once when len(list) reaches short (8)",
	"localetag.Tag.Keyword":           "called only on canonicalized tags with unique 2-character ASCII keys (<= 1296 entries)",
	"localetag.Tag.WithKeyword":       "called only on canonicalized tags with unique 2-character ASCII keys (<= 1296 entries)",
	"localetag.Tag.WithoutKeyword":    "called only on canonicalized tags with unique 2-character ASCII keys (<= 1296 entries)",

	// intl/locale
	"intl/locale.applyAlias":                "iterates over variants of a fixed CLDR language alias replacement",
	"intl/locale.localeFromConfig":          "parses host locale configuration file and checks 3 fixed env keys",
	"intl/locale.isSubdivisionSuffix":       "checks at most 4 bytes of a subdivision suffix",
	"intl/locale.CalendarsOf":               "iterates over fixed CLDR calendar preference list for a region",
	"intl/locale.collationsOf":              "inner loop iterates over fixed CLDR collation list for a locale; outer parent-chain loop polls",
	"intl/locale.NumberingSystems":          "copies fixed CLDR numbering system table (~70 entries)",
	"intl/locale.WeekInfoOf":                "at most 7 iterations for days of the week",
	"intl/locale.AddLikelySubtags":          "checks at most 4 likely-subtag lookup keys",
	"intl/locale.RemoveLikelySubtags":       "tests 3 fixed trial LanguageIDs",
	"intl/locale.NewMatcher":                "test-only constructor indexing an ordered subset of available CLDR locale identifiers",
	"intl/locale.languageLocales.exactForm": "scans supported CLDR spellings of a single (language, script, region) tuple",
	"intl/locale.likelyIndex.matchLanguage": "scans fixed CLDR supported locales for a single language",
	"intl/locale.matcher.matchingLocale":    "scans fixed CLDR related-languages distance list for one language",
	"intl/locale.LookupField":               "walks resolved CLDR locale parent chain (at most ~4 steps)",
	"intl/locale.ResolveLocale":             "iterates over fixed ECMA-402 relevant extension keys (<= 5 keys)",

	// intl/collate
	"intl/collate.appendValue":                     "appends CEs from fixed UCA root expansion table for a single code point (<= 255)",
	"intl/collate.appendImplicit":                  "scans fixed UCA implicit-weight range table",
	"intl/collate.decodeTailoring":                 "decodes embedded static CLDR collation tailoring table once per locale",
	"intl/collate.find":                            "walks resolved CLDR collation parent chain (at most ~4 steps)",
	"intl/collate.defaultType":                     "walks resolved CLDR collation parent chain (at most ~4 steps)",
	"intl/collate.tailoring.reorderCE":             "scans fixed CLDR tailoring script-reordering ranges",
	"intl/collate.Collator.generate":               "inner loop processes CEs emitted for a single rune or numeric segment (<= 255); outer loop polls",
	"intl/collate.appendNumericSegment":            "emits at most 254 numeric segment digits; preceding scan loop polls",
	"intl/collate.rootCandidates.longestPrefix":    "scans fixed UCA root contractions for a single starter rune",
	"intl/collate.rootCandidates.find":             "scans fixed UCA root contractions for a single starter rune",
	"intl/collate.complexCandidates.longestPrefix": "scans fixed CLDR tailoring contractions for a single starter rune",
	"intl/collate.complexCandidates.find":          "scans fixed CLDR tailoring contractions for a single starter rune",
	"intl/collate.matchComplex":                    "scans fixed CLDR tailoring prefixed contractions for a single starter rune",
	"intl/collate.compareBackwardsSecondary":       "every iteration polls via segment and lastWeight closures on non-empty slices",

	// intl/calendar
	"intl/calendar.init":                       "initializes 15 fixed built-in calendars at package init",
	"intl/calendar.Lookup":                     "linear scan of 15 fixed built-in calendars",
	"intl/calendar.Calendar.Date":              "scans months in a calendar year (<= 13 months)",
	"intl/calendar.Calendar.eastAsianDate":     "scans months in an East Asian calendar year (<= 13 months)",
	"intl/calendar.Calendar.era":               "scans 5 fixed Japanese eras",
	"intl/calendar.Calendar.epochDays":         "sums days of preceding months in a calendar year (<= 12 months)",
	"intl/calendar.Calendar.yearOfEra":         "scans 5 fixed Japanese eras",
	"intl/calendar.Calendar.maxDaysInMonth":    "fixed 60-year window around 1972",
	"intl/calendar.simpleEastAsianYear":        "advances across at most 3 pre-new-year and 13 in-year lunar months",
	"intl/calendar.hebrew.yearOf":              "adjusts linear Hebrew year estimate by at most 1-2 years",
	"intl/calendar.persian.yearOf":             "adjusts linear Persian year estimate by at most 1-2 years",
	"intl/calendar.tabularHijri.yearOf":        "adjusts linear Hijri year estimate by at most 1-2 years",
	"intl/calendar.umalqura.yearOf":            "adjusts tabular Hijri year estimate by at most 1-2 years",
	"intl/calendar.Calendar.latestInISOYear":   "scans calendar years overlapping a single ISO year (<= 3 years)",
	"intl/calendar.Calendar.referenceDay":      "scans fixed 1900..1972 and 1973..2035 reference year ranges (<= 140 years)",
	"intl/calendar.Calendar.balanceMonths":     "adjusts mean-months-per-year estimate by a few years",
	"intl/calendar.temporalCalendar.DateUntil": "adjusts year/month difference from within 2 years/months or 1 year (<= 14 steps)",

	// intl/plural
	"intl/plural.lookup":           "walks resolved CLDR locale parent chain (at most ~4 steps)",
	"intl/plural.rules":            "parses fixed CLDR plural rule string for a locale (<= 5 categories, cached)",
	"intl/plural.parseCondition":   "parses fixed CLDR plural rule or/and clauses (cached)",
	"intl/plural.parseRelation":    "parses fixed CLDR plural rule relation ranges (cached)",
	"intl/plural.trimLeftZeros":    "inner loop scans at most pollStep bytes per poll in outer loop",
	"intl/plural.trimRightZeros":   "inner loop scans at most pollStep bytes per poll in outer loop",
	"intl/plural.relation.matches": "checks fixed CLDR plural relation ranges for a single rule",
	"intl/plural.Select":           "evaluates <= 5 CLDR plural rules for a locale; operand loops poll",
	"intl/plural.Categories":       "iterates over 6 fixed plural categories and <= 5 locale rules",
	"intl/plural.rangeTable":       "parses fixed CLDR plural range table (<= 36 entries, cached)",

	// intl/number
	"intl/number.newLocaleData":                 "walks resolved CLDR locale parent chain (at most ~4 steps)",
	"intl/number.localeData.lookup":             "walks resolved CLDR locale parent chain (at most ~4 steps)",
	"intl/number.localeData.currencySymbol":     "checks 2 numbering systems (locale default and latn)",
	"intl/number.compact.exponentForMagnitude":  "scans magnitudes from min(mag, 19) down to 3 (<= 17 iterations)",
	"intl/number.positiveSubpattern":            "scans fixed CLDR number pattern string",
	"intl/number.skipDecimalDigits":             "inner loop scans at most scanStep bytes per poll in outer loop",
	"intl/number.skipRadixDigits":               "inner loop scans at most scanStep bytes per poll in outer loop",
	"intl/number.trimLeftZeros":                 "inner loop scans at most scanStep bytes per poll in outer loop",
	"intl/number.trimRightZeros":                "inner loop scans at most scanStep bytes per poll in outer loop",
	"intl/number.parseExponent":                 "guarded by len(e) <= maxExpDigits (16)",
	"intl/number.mulSmall":                      "drains carry from small rounding increment (<= 4 decimal digits)",
	"intl/number.toRawPrecision":                "trims at most maxP - minP trailing zeros (<= 20 significant digits)",
	"intl/number.toRawFixed":                    "trims at most maxF - minF trailing zeros (<= 100 fraction digits)",
	"intl/number.isZeroDecimal":                 "scans formatted scientific/compact decimal; exits within minIntDigits (<= 21) + maxFracDigits (<= 100) bytes",
	"intl/number.withAffixOf":                   "copies tokens from fixed CLDR number pattern prefix/suffix",
	"intl/number.Formatter.affixParts":          "converts tokens of a fixed CLDR number pattern affix",
	"intl/number.appendAffixParts":              "iterates over fixed 3-element Part slice",
	"intl/number.DigitsOf":                      "extracts 10 digits of a CLDR numbering system",
	"intl/number.Formatter.writeTransliterated": "transliterates a single CLDR digit group (<= 4 digits); outer group loop polls",
	"intl/number.subpattern.has":                "scans tokens of a fixed CLDR number subpattern",
	"intl/number.splitUnquoted":                 "splits a fixed CLDR number pattern string",
	"intl/number.parseSubpattern":               "parses a fixed CLDR number subpattern string",
	"intl/number.parseAffix":                    "parses a fixed CLDR number affix string",
	"intl/number.pattern.affix":                 "processes tokens of a fixed CLDR number pattern affix",
	"intl/number.codePoints":                    "counts runes in fixed CLDR middle/outer affix parts (not digit parts)",

	// intl/date
	"intl/date.newLocaleData":                      "walks resolved CLDR locale parent chain (at most ~4 steps)",
	"intl/date.localeData.lookupStatus":            "walks resolved CLDR locale parent chain (at most ~4 steps)",
	"intl/date.localeData.calendar":                "checks <= 2 fixed CLDR calendar tables",
	"intl/date.localeData.calendarFields":          "reads fixed CLDR calendar fields across <= 2 tables and <= ~4 parent locales",
	"intl/date.sortedKeys":                         "copies keys of fixed CLDR date/interval format map for one locale",
	"intl/date.Formatter.FormatLocaleText":         "concatenates parts of a fixed CLDR date-time pattern",
	"intl/date.Formatter.Format":                   "post-processes parts of a fixed CLDR date-time pattern",
	"intl/date.Formatter.formatItems":              "formats items of a fixed CLDR date-time pattern",
	"intl/date.Formatter.formatFieldParts":         "formats items of a fixed CLDR date-time pattern",
	"intl/date.Formatter.field":                    "pads fractional seconds to pattern S width (<= 3 digits)",
	"intl/date.dayPeriodRulesOf":                   "walks resolved available CLDR locale subtags and parses fixed CLDR day period rules",
	"intl/date.periodOfHour":                       "scans fixed CLDR day period rules for one locale (<= 8 rules)",
	"intl/date.hasRule":                            "scans fixed CLDR day period rules for one locale (<= 8 rules)",
	"intl/date.newGenerator":                       "loads fixed CLDR available formats for a locale/calendar (cached)",
	"intl/date.generator.add":                      "deduplicates against fixed CLDR pattern list for one locale (cached)",
	"intl/date.generator.bestRaw":                  "scores fixed CLDR patterns for one locale",
	"intl/date.generator.mapHourLetters":           "maps hour letters of a bounded ECMA-402/CLDR skeleton",
	"intl/date.generator.bestAppending":            "clears at least one bit of the 16-bit missing-fields mask per iteration",
	"intl/date.generator.adjust":                   "adjusts items of a fixed CLDR date-time pattern",
	"intl/date.newIntervalInfo":                    "loads fixed CLDR interval formats for a locale/calendar (cached)",
	"intl/date.skeletonWidths":                     "counts letters in a bounded ECMA-402/CLDR date skeleton",
	"intl/date.intervalInfo.bestSkeleton":          "scores fixed CLDR interval skeletons for one locale",
	"intl/date.rangeFormat.normalizeHours":         "scans a bounded ECMA-402/CLDR date skeleton",
	"intl/date.splitSkeleton":                      "splits a bounded ECMA-402/CLDR date skeleton",
	"intl/date.splitInterval":                      "splits a fixed CLDR interval pattern",
	"intl/date.adjustWidths":                       "adjusts field widths of a fixed CLDR interval pattern",
	"intl/date.replaceUnquotedFields":              "checks 4 fixed letter replacements and updates a fixed CLDR interval pattern",
	"intl/date.newRangeFormat":                     "iterates over fixed 3- or 4-element calendar field lists",
	"intl/date.isFieldIgnored":                     "scans items of a fixed CLDR date pattern",
	"intl/date.Formatter.flexibleDayPeriodDiffers": "scans items of a fixed CLDR date pattern",
	"intl/date.Formatter.timeZoneDiffers":          "scans items of a fixed CLDR date pattern",
	"intl/date.fallbackReversed":                   "scans fixed CLDR interval fallback message pattern",
	"intl/date.Formatter.FormatRange":              "wraps parts of a fixed CLDR date-time pattern with shared source",
	"intl/date.Formatter.fallback":                 "substitutes {0}/{1} in fixed CLDR interval fallback/dateTime pattern",
	"intl/date.splitMessage":                       "splits fixed CLDR date-time message pattern on {0}/{1}",
	"intl/date.mergeLiterals":                      "merges adjacent literal parts of a formatted date range",
	"intl/date.withSources":                        "assigns startRange/endRange/shared sources over bounded date range parts",
	"intl/date.hourCycleOf":                        "scans items of a fixed CLDR date-time pattern",
	"intl/date.replaceHourCycle":                   "replaces hour letters in a fixed CLDR date-time pattern",
	"intl/date.skeletonFor":                        "emits FractionalSecondDigits 'S' letters (<= 3)",
	"intl/date.generator.timeStylePattern":         "rewrites hour letters in a fixed CLDR time-style skeleton",
	"intl/date.Format.Components":                  "extracts ECMA-402 components from a fixed CLDR date-time pattern",
	"intl/date.parsePattern":                       "parses a fixed CLDR date-time pattern or bounded skeleton",
	"intl/date.appendItems":                        "appends items of a fixed CLDR date-time pattern",
	"intl/date.pattern.hasField":                   "scans items of a fixed CLDR date-time pattern",
	"intl/date.pattern.hasLiteralRune":             "scans items of a fixed CLDR date-time pattern",
	"intl/date.pattern.String":                     "serializes items of a fixed CLDR date-time pattern",
	"intl/date.quoteLiteral":                       "quotes a literal segment of a fixed CLDR date-time pattern",
	"intl/date.substituteMessage":                  "substitutes {0}/{1}/{2} in fixed CLDR date-time message pattern",
	"intl/date.formatMessage":                      "substitutes {0}/{1}/{2} in fixed CLDR GMT message pattern",
	"intl/date.HourCycles":                         "scans fixed CLDR allowed hour symbols for a region (<= 4 entries)",
	"intl/date.TemporalComponents":                 "iterates over fixed ECMA-402 Temporal date-time component lists (<= 9 items)",
	"intl/date.Format.Adjust":                      "iterates over 11 fixed ECMA-402 component names and allowed subset",
	"intl/date.canonicalIndex":                     "scans fixed fieldTypes table (~50 entries)",
	"intl/date.newSkeletonItems":                   "processes items of a fixed CLDR pattern or bounded skeleton",
	"intl/date.skeleton.base":                      "emits base letters for fixed fieldCount (16) skeleton fields",
	"intl/date.skeleton.String":                    "emits letters for fixed fieldCount (16) skeleton fields",
	"intl/date.countryOf":                          "builds zone-to-country map once over fixed IANA primary zones via sync.Once",
	"intl/date.metazoneOf":                         "scans fixed CLDR metazone usage intervals for a single time zone",
	"intl/date.zoneFormatter.gmt":                  "formats fixed CLDR GMT offset pattern (+HH:mm)",
	"intl/date.padUint":                            "pads formatted date/time uint to width w (<= 4)",

	// intl/displaynames
	"intl/displaynames.Names.Language": "canonical tags have unique variants and exit on first unknown variant, bounding iterations by fixed CLDR variant table",
	"intl/displaynames.replacePair":    "substitutes {0}/{1} in fixed CLDR locale display pattern",

	// intl/list
	"intl/list.nextPlaceable":      "scans fixed CLDR list pattern string",
	"intl/list.parseNestedPattern": "parses fixed CLDR list pattern string",
	"intl/list.appendNestedPieces": "appends pieces of a fixed CLDR list pattern (<= 3 pieces)",
	"intl/list.deconstruct":        "deconstructs fixed CLDR list pattern string",

	// intl/duration
	"intl/duration.Duration.sign":           "scans 10 fixed duration unit fields",
	"intl/duration.withUnit":                "tags parts of a single formatted float64 duration unit",
	"intl/duration.Formatter.formatNumeric": "tags parts of a single ungrouped numeric duration unit (<= 5 parts)",
	"intl/duration.Formatter.listParts":     "formats list of at most 10 duration units",

	// intl/segment
	"intl/segment.appendCJBreaks":      "inner loops bounded by maxWord constant; outer loop polls",
	"intl/segment.loadTrie":            "decompresses embedded static word-break dictionary once per process via sync.OnceValue",
	"intl/segment.wordTrie.candidates": "walks fixed dictionary wordTrie; bounded by trie depth (max word length)",
	"intl/segment.wordTrie.chooseWord": "iterates over dictionary word candidates at one position (bounded by trie depth)",

	// builtin/intl
	"builtin/intl.createCollator":                    "iterates over 3 fixed caseFirst values",
	"builtin/intl.lastStarter":                       "scans backward within a single caseChunk (<= 65536 bytes); outer chunk loop polls",
	"builtin/intl.createDateTimeFormat":              "iterates over 11 fixed ECMA-402 DateTimeFormat component options",
	"builtin/intl.dateTimeFormatData.formatDateTime": "concatenates parts of a fixed CLDR date-time pattern",
	"builtin/intl.dateTimeFormatFormatRange":         "concatenates parts of a fixed CLDR date-time range pattern",
	"builtin/intl.isASCII":                           "only called on 2-, 3-, or 4-byte region/script codes",
	"builtin/intl.toDurationRecord":                  "reads 10 fixed ECMA-402 duration fields",
	"builtin/intl.durationFormatData.format":         "concatenates parts of a formatted duration (<= 10 units)",
	"builtin/intl.greekUpper":                        "iterates over NFD combining marks of a single rune (<= 4 marks); outer loop polls",
	"builtin/intl.intlSupportedValuesOf":             "copies fixed CLDR currency code table (~300 entries)",
	"builtin/intl.listFormatFormat":                  "backs up at most 3 UTF-8/WTF-8 continuation bytes; outer chunk loop polls",
	"builtin/intl.resolvedOptions":                   "populates fixed small list of resolvedOptions key-value pairs (<= 16 pairs)",
	"builtin/intl.asciiLower":                        "chunked inner loops bounded by chunk (<= 65536 bytes); outer loop polls",
	"builtin/intl.parseVariants":                     "inner loop scans at most 9 bytes per variant subtag; outer loop polls",
	"builtin/intl.newLocale":                         "merges at most 7 Intl.Locale option keywords into tag",
	"builtin/intl.localeGetWeekInfo":                 "copies at most 7 weekend day numbers",
	"builtin/intl.relativeTimeFormatData.partition":  "substitutes formatted float64 parts into fixed CLDR relative-time pattern",
	"builtin/intl.relativeTimeFormatFormat":          "concatenates parts of a single formatted relative time",
	"builtin/intl.segmentsData.unitToByte":           "binary-searches checkpoint table then scans within one segmentBlockBytes (4096-byte) block",
	"builtin/intl.segmentsData.byteToUnit":           "binary-searches checkpoint table then scans within one segmentBlockBytes (4096-byte) block",

	// internal/datetime
	"datetime.YearFromTime":             "adjusts floor year estimate by at most 1-2 years",
	"datetime.monthFromTime":            "scans at most 11 months (month < 11)",
	"datetime.pad":                      "zero-pads date/time fields to fixed width <= 6",
	"datetime.scanner.fixed":            "reads fixed-width digit fields (n <= 6)",
	"datetime.zoneIDs":                  "runs once via sync.Once over static IANA zone tables",
	"datetime.isZoneName":               "guarded by len(name) <= maxZoneNameLength (64 bytes)",
	"datetime.PrimaryZones":             "copies static IANA zoneTab table",
	"datetime.ZonesOfCountry":           "scans static IANA zoneTab table",
	"datetime.parseTZifBlock":           "parses cached host TZif database file (typecnt <= 256)",
	"datetime.readCString":              "scans NUL-terminated abbreviation in cached host TZif file",
	"datetime.parsePOSIXName":           "parses short POSIX TZ abbreviation in cached host TZif footer",
	"datetime.parsePOSIXInt":            "parses at most maxDigits (<= 3) digits in cached host TZif footer",
	"datetime.gregorianYearFromUnixSec": "adjusts floor year estimate by at most 1-2 years",
	"datetime.posixTZ.lookup":           "scans fixed 5-year window and at most one 400-year Gregorian cycle",
	"datetime.tzifZone.nextTransition":  "scans explicit transitions of a cached host TZif file",
	"datetime.tzifZone.prevTransition":  "scans explicit transitions of a cached host TZif file",
	"datetime.UTC":                      "advances across transitions in a fixed 48-hour window",
	"datetime.nextOffsetChange":         "samples a fixed 48-hour window in 1-hour steps (<= 48 iterations)",
	"datetime.offsetChange":             "binary-searches a 3600-second interval (<= 12 iterations)",
}

// unpolledLoopAllowlistDarwin lists darwin-only functions whose loops have been verified to be
// bounded by a constant or structural invariant without calling a cancellation poller directly.
var unpolledLoopAllowlistDarwin = map[string]string{
	"intl/locale.systemLocale": "scans NUL-terminated macOS CoreFoundation current locale identifier",
}

var unpolledLoopAllowlistNotJS = map[string]string{
	"datetime.findZoneInZip": "scans host ZONEINFO zip archive for an allowlisted IANA zone ID",
	"datetime.findZoneInDir": "walks path components of an allowlisted IANA zone ID in host zoneinfo dirs",
}

var unpolledLoopAllowlistJS = map[string]string{
	"datetime.addPlatformZoneIDs": "runs once via sync.Once over host Intl.supportedValuesOf(\"timeZone\")",
}

// TestRuntimeLoopPolling enforces default-deny loop polling across JS-input-facing runtime
// packages. Every ForStmt and RangeStmt must either call a recognized polling function/method
// (or 1-hop polling helper), have a provably bounded iteration count in AST/types, or belong
// to a function in unpolledLoopAllowlist with an explicit constant/structural bound.
func TestRuntimeLoopPolling(t *testing.T) {
	checkJustification := func(listName string, list map[string]string) {
		for name, reason := range list {
			lower := strings.ToLower(reason)
			if strings.Contains(lower, "fast path") || strings.Contains(lower, "convenience") {
				t.Errorf("%s[%q] uses forbidden justification %q", listName, name, reason)
			}
		}
	}
	checkJustification("unpolledLoopAllowlist", unpolledLoopAllowlist)
	checkJustification("unpolledLoopAllowlistDarwin", unpolledLoopAllowlistDarwin)
	checkJustification("unpolledLoopAllowlistNotJS", unpolledLoopAllowlistNotJS)
	checkJustification("unpolledLoopAllowlistJS", unpolledLoopAllowlistJS)

	checkAllPrograms(t, func(t *testing.T, prog *program) {
		allowlist := maps.Clone(unpolledLoopAllowlist)
		if prog.goos == "darwin" || prog.goos == "ios" {
			maps.Copy(allowlist, unpolledLoopAllowlistDarwin)
		}
		if prog.goos == "js" {
			maps.Copy(allowlist, unpolledLoopAllowlistJS)
		} else {
			maps.Copy(allowlist, unpolledLoopAllowlistNotJS)
		}

		// Core polling functions and methods.
		corePollFuncs := map[types.Object]bool{}
		for _, name := range []string{
			"agent.Poll",
			"agent.PollAt",
			"agent.PollStep",
			"Poller.Poll",
			"Poller.PollAtIndex",
			"ExecutionContext.proxyEnter",
			"ExecutionContext.pushNative",
			"agent.pushFrame",
		} {
			for _, obj := range prog.function(t, name) {
				corePollFuncs[used(obj)] = true
			}
		}
		for _, fn := range pollPacerMethods(t, prog) {
			corePollFuncs[used(fn)] = true
		}
		for _, p := range prog.pkgs {
			if p.path != modulePath+"/internal/poll" {
				continue
			}
			if tn, ok := p.pkg.Scope().Lookup("Poller").(*types.TypeName); ok {
				if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
					for m := range iface.Methods() {
						if m.Name() == "Poll" {
							corePollFuncs[used(m)] = true
						}
					}
				}
			}
			if tn, ok := p.pkg.Scope().Lookup("Func").(*types.TypeName); ok {
				if named, ok := tn.Type().(*types.Named); ok {
					for m := range named.Methods() {
						if m.Name() == "Poll" {
							corePollFuncs[used(m)] = true
						}
					}
				}
			}
			break
		}

		// Package-local step/enter pollers.
		pollStepNames := map[string]bool{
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
			"datetime.scanner.step":   true,
			"ekuma.valueOfState.step": true,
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

		isDirectPollCall := func(p *checkedPackage, call *ast.CallExpr, pollSet map[types.Object]bool) bool {
			id := calleeIdent(call.Fun)
			if id == nil {
				return false
			}
			obj := used(p.info.Uses[id])
			if pollSet[obj] {
				return true
			}
			// Calling a func() parameter, variable, or field named poll counts as polling.
			if v, ok := obj.(*types.Var); ok && v.Name() == "poll" {
				if sig, ok := v.Type().Underlying().(*types.Signature); ok && sig.Params().Len() == 0 && sig.Results().Len() == 0 {
					return true
				}
			}
			return false
		}

		// Register package-local step/enter pollers into corePollFuncs.
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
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
					if pollStepNames[shortOwner(p, fn)] {
						corePollFuncs[used(fobj)] = true
					}
				}
			}
		}

		// Build 1-hop polling helper set: functions whose body directly calls a core poller.
		pollFuncs := maps.Clone(corePollFuncs)
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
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
					hasCorePoll := false
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						if hasCorePoll {
							return false
						}
						if _, isLit := n.(*ast.FuncLit); isLit {
							return false
						}
						if call, ok := n.(*ast.CallExpr); ok && isDirectPollCall(p, call, corePollFuncs) {
							hasCorePoll = true
							return false
						}
						return true
					})
					if hasCorePoll {
						pollFuncs[used(fobj)] = true
					}
				}
			}
		}

		constIntVal := func(p *checkedPackage, expr ast.Expr) (int64, bool) {
			if expr == nil {
				return 0, false
			}
			tv, ok := p.info.Types[expr]
			if !ok || tv.Value == nil || tv.Value.Kind() != constant.Int {
				return 0, false
			}
			return constant.Int64Val(tv.Value)
		}

		fixedArrayBound := func(p *checkedPackage, expr ast.Expr) (int64, bool) {
			if expr == nil {
				return 0, false
			}
			t := p.info.TypeOf(expr)
			if t == nil {
				return 0, false
			}
			t = types.Unalias(t)
			if ptr, ok := t.(*types.Pointer); ok {
				t = types.Unalias(ptr.Elem())
			}
			if arr, ok := t.(*types.Array); ok {
				return arr.Len(), true
			}
			// Constant string literal (e.g. for _, c := range "abc")
			if tv, ok := p.info.Types[expr]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
				return int64(len(constant.StringVal(tv.Value))), true
			}
			return 0, false
		}

		isSmallConstExpr := func(p *checkedPackage, expr ast.Expr, limit int64) bool {
			if v, ok := constIntVal(p, expr); ok && v >= 0 && v <= limit {
				return true
			}
			// len(fixedArray)
			if call, ok := ast.Unparen(expr).(*ast.CallExpr); ok && len(call.Args) == 1 {
				if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
					if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "len" {
						if n, ok := fixedArrayBound(p, call.Args[0]); ok && n <= limit {
							return true
						}
					}
				}
			}
			return false
		}

		// Checks whether expr is bounded by <= limit (either constant, len(fixedArray), or min(..., <= limit)).
		var isBoundedBy func(p *checkedPackage, expr ast.Expr, limit int64, blockVars map[*types.Var]ast.Expr, depth int) bool
		isBoundedBy = func(p *checkedPackage, expr ast.Expr, limit int64, blockVars map[*types.Var]ast.Expr, depth int) bool {
			if expr == nil || depth > 4 {
				return false
			}
			expr = ast.Unparen(expr)
			if isSmallConstExpr(p, expr, limit) {
				return true
			}
			if id, ok := expr.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok && blockVars[v] != nil {
					return isBoundedBy(p, blockVars[v], limit, blockVars, depth+1)
				}
				return false
			}
			if call, ok := expr.(*ast.CallExpr); ok {
				if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
					if bi, ok := p.info.Uses[id].(*types.Builtin); ok {
						switch bi.Name() {
						case "min":
							for _, arg := range call.Args {
								if isBoundedBy(p, arg, limit, blockVars, depth+1) {
									return true
								}
							}
						case "len":
							if len(call.Args) == 1 {
								if n, ok := fixedArrayBound(p, call.Args[0]); ok && n <= limit {
									return true
								}
							}
						}
					}
				}
			}
			return false
		}

		// Checks whether expr is base + K (or min(base + K, ...)) where K <= limit.
		isOffsetBounded := func(p *checkedPackage, base ast.Expr, bound ast.Expr, limit int64, blockVars map[*types.Var]ast.Expr) bool {
			baseID, baseIsID := ast.Unparen(base).(*ast.Ident)
			var baseVar *types.Var
			if baseIsID {
				baseVar, _ = p.info.Uses[baseID].(*types.Var)
			}
			var check func(e ast.Expr, depth int) bool
			check = func(e ast.Expr, depth int) bool {
				if e == nil || depth > 4 {
					return false
				}
				e = ast.Unparen(e)
				if id, ok := e.(*ast.Ident); ok {
					if v, ok := p.info.Uses[id].(*types.Var); ok && blockVars[v] != nil {
						return check(blockVars[v], depth+1)
					}
					return false
				}
				if call, ok := e.(*ast.CallExpr); ok {
					if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
						if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "min" {
							for _, arg := range call.Args {
								if check(arg, depth+1) {
									return true
								}
							}
						}
					}
					return false
				}
				if bin, ok := e.(*ast.BinaryExpr); ok && bin.Op == token.ADD {
					// base + delta or delta + base
					matchesBase := func(side ast.Expr) bool {
						if baseVar == nil {
							return false
						}
						if sid, ok := ast.Unparen(side).(*ast.Ident); ok {
							return p.info.Uses[sid] == baseVar
						}
						return false
					}
					if matchesBase(bin.X) && isBoundedBy(p, bin.Y, limit, blockVars, 0) {
						return true
					}
					if matchesBase(bin.Y) && isBoundedBy(p, bin.X, limit, blockVars, 0) {
						return true
					}
				}
				return false
			}
			return check(bound, 0)
		}

		// Checks whether expr is a slice expression s[lo:hi] bounded to <= maxChunk in the same block.
		isChunkReslice := func(p *checkedPackage, sliceExpr *ast.SliceExpr, blockVars map[*types.Var]ast.Expr) bool {
			const maxChunk = int64(storage.PollChunk)
			if sliceExpr.High == nil {
				return false
			}
			if sliceExpr.Low == nil {
				if isBoundedBy(p, sliceExpr.High, maxChunk, blockVars, 0) {
					return true
				}
			} else if isOffsetBounded(p, sliceExpr.Low, sliceExpr.High, maxChunk, blockVars) {
				return true
			}
			if hi, ok := constIntVal(p, sliceExpr.High); ok && hi <= maxChunk {
				return true
			}
			return false
		}

		isChunkSliceExpr := func(p *checkedPackage, expr ast.Expr, blockVars map[*types.Var]ast.Expr) bool {
			expr = ast.Unparen(expr)
			if se, ok := expr.(*ast.SliceExpr); ok && isChunkReslice(p, se, blockVars) {
				return true
			}
			if id, ok := expr.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok && blockVars[v] != nil {
					if se, ok := ast.Unparen(blockVars[v]).(*ast.SliceExpr); ok && isChunkReslice(p, se, blockVars) {
						return true
					}
				}
			}
			return false
		}

		// Flatten top-level && conjuncts in a condition expression.
		var conjuncts func(e ast.Expr) []ast.Expr
		conjuncts = func(e ast.Expr) []ast.Expr {
			e = ast.Unparen(e)
			if bin, ok := e.(*ast.BinaryExpr); ok && bin.Op == token.LAND {
				return append(conjuncts(bin.X), conjuncts(bin.Y)...)
			}
			return []ast.Expr{e}
		}

		isProvablyBoundedLoop := func(p *checkedPackage, loop ast.Node, blockVars map[*types.Var]ast.Expr) bool {
			const maxIter = int64(poll.Interval)
			switch l := loop.(type) {
			case *ast.RangeStmt:
				if n, ok := fixedArrayBound(p, l.X); ok && n <= maxIter {
					return true
				}
				if isBoundedBy(p, l.X, maxIter, blockVars, 0) {
					return true
				}
				if isChunkSliceExpr(p, l.X, blockVars) {
					return true
				}
				return false
			case *ast.ForStmt:
				if l.Init == nil || l.Cond == nil || l.Post == nil {
					return false
				}
				initAssign, ok := l.Init.(*ast.AssignStmt)
				if !ok || len(initAssign.Lhs) != 1 || len(initAssign.Rhs) != 1 {
					return false
				}
				initID, ok := ast.Unparen(initAssign.Lhs[0]).(*ast.Ident)
				if !ok {
					return false
				}
				var loopVar *types.Var
				if def, ok := p.info.Defs[initID].(*types.Var); ok {
					loopVar = def
				} else if use, ok := p.info.Uses[initID].(*types.Var); ok {
					loopVar = use
				}
				if loopVar == nil {
					return false
				}
				initVal, initIsConst := constIntVal(p, initAssign.Rhs[0])

				incOK := false
				decOK := false
				switch post := l.Post.(type) {
				case *ast.IncDecStmt:
					if pid, ok := ast.Unparen(post.X).(*ast.Ident); ok && p.info.Uses[pid] == loopVar {
						incOK = post.Tok == token.INC
						decOK = post.Tok == token.DEC
					}
				case *ast.AssignStmt:
					if len(post.Lhs) == 1 && len(post.Rhs) == 1 {
						if pid, ok := ast.Unparen(post.Lhs[0]).(*ast.Ident); ok && p.info.Uses[pid] == loopVar {
							if step, ok := constIntVal(p, post.Rhs[0]); ok && step > 0 {
								incOK = post.Tok == token.ADD_ASSIGN
								decOK = post.Tok == token.SUB_ASSIGN
							}
						}
					}
				}

				for _, conj := range conjuncts(l.Cond) {
					condBin, ok := ast.Unparen(conj).(*ast.BinaryExpr)
					if !ok {
						continue
					}
					lhsID, ok := ast.Unparen(condBin.X).(*ast.Ident)
					if !ok || p.info.Uses[lhsID] != loopVar {
						continue
					}
					switch condBin.Op {
					case token.LSS, token.LEQ:
						if !incOK {
							continue
						}
						if initIsConst {
							if bound, ok := constIntVal(p, condBin.Y); ok {
								span := bound - initVal
								if condBin.Op == token.LEQ {
									span++
								}
								if span >= 0 && span <= maxIter {
									return true
								}
							}
							if initVal >= 0 && isBoundedBy(p, condBin.Y, maxIter, blockVars, 0) {
								return true
							}
							if initVal >= 0 {
								if call, ok := ast.Unparen(condBin.Y).(*ast.CallExpr); ok && len(call.Args) == 1 {
									if cid, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
										if bi, ok := p.info.Uses[cid].(*types.Builtin); ok && bi.Name() == "len" && isChunkSliceExpr(p, call.Args[0], blockVars) {
											return true
										}
									}
								}
							}
						}
						// for i := base; i < end; i++ where end = min(base+K, ...)
						if isOffsetBounded(p, initAssign.Rhs[0], condBin.Y, maxIter, blockVars) {
							return true
						}
					case token.GTR, token.GEQ:
						if !decOK {
							continue
						}
						if initIsConst {
							if bound, ok := constIntVal(p, condBin.Y); ok {
								span := initVal - bound
								if condBin.Op == token.GEQ {
									span++
								}
								if span >= 0 && span <= maxIter {
									return true
								}
							}
						}
					}
				}
			}
			return false
		}

		loopPolls := func(p *checkedPackage, loop ast.Node) bool {
			var roots []ast.Node
			switch l := loop.(type) {
			case *ast.ForStmt:
				roots = []ast.Node{l.Init, l.Cond, l.Post, l.Body}
			case *ast.RangeStmt:
				roots = []ast.Node{l.X, l.Body}
			}
			polled := false
			for _, root := range roots {
				if root == nil || polled {
					continue
				}
				ast.Inspect(root, func(n ast.Node) bool {
					if polled {
						return false
					}
					if n != root {
						switch n.(type) {
						case *ast.FuncLit:
							return false
						}
					}
					if call, ok := n.(*ast.CallExpr); ok && isDirectPollCall(p, call, pollFuncs) {
						polled = true
						return false
					}
					return true
				})
			}
			return polled
		}

		usedAllow := map[string]bool{}
		var unpolledCount int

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

					var walkBlock func(stmts []ast.Stmt, parentVars map[*types.Var]ast.Expr)
					walkBlock = func(stmts []ast.Stmt, parentVars map[*types.Var]ast.Expr) {
						blockVars := maps.Clone(parentVars)
						if blockVars == nil {
							blockVars = map[*types.Var]ast.Expr{}
						}
						for _, stmt := range stmts {
							if as, ok := stmt.(*ast.AssignStmt); ok && len(as.Lhs) == len(as.Rhs) {
								for j, lhs := range as.Lhs {
									if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
										if v, ok := p.info.Defs[id].(*types.Var); ok {
											blockVars[v] = as.Rhs[j]
										} else if v, ok := p.info.Uses[id].(*types.Var); ok {
											blockVars[v] = as.Rhs[j]
										}
									}
								}
							}
							switch s := stmt.(type) {
							case *ast.ForStmt:
								if !loopPolls(p, s) && !isProvablyBoundedLoop(p, s, blockVars) {
									if allowlist[owner] != "" {
										usedAllow[owner] = true
									} else {
										unpolledCount++
										t.Errorf("%v: %s has unpolled for loop", p.fset.Position(s.Pos()), owner)
									}
								}
								walkBlock(s.Body.List, blockVars)
							case *ast.RangeStmt:
								if !loopPolls(p, s) && !isProvablyBoundedLoop(p, s, blockVars) {
									if allowlist[owner] != "" {
										usedAllow[owner] = true
									} else {
										unpolledCount++
										t.Errorf("%v: %s has unpolled range loop", p.fset.Position(s.Pos()), owner)
									}
								}
								walkBlock(s.Body.List, blockVars)
							case *ast.BlockStmt:
								walkBlock(s.List, blockVars)
							case *ast.IfStmt:
								walkBlock(s.Body.List, blockVars)
								if s.Else != nil {
									walkBlock([]ast.Stmt{s.Else}, blockVars)
								}
							case *ast.SwitchStmt:
								walkBlock(s.Body.List, blockVars)
							case *ast.TypeSwitchStmt:
								walkBlock(s.Body.List, blockVars)
							case *ast.CaseClause:
								walkBlock(s.Body, blockVars)
							case *ast.SelectStmt:
								walkBlock(s.Body.List, blockVars)
							case *ast.CommClause:
								walkBlock(s.Body, blockVars)
							case *ast.LabeledStmt:
								walkBlock([]ast.Stmt{s.Stmt}, blockVars)
							default:
								// Also inspect FuncLits inside statements.
								ast.Inspect(stmt, func(n ast.Node) bool {
									if lit, ok := n.(*ast.FuncLit); ok && lit.Body != nil {
										walkBlock(lit.Body.List, nil)
										return false
									}
									return true
								})
							}
						}
					}
					walkBlock(fn.Body.List, nil)
				}
			}
		}
		if unpolledCount > 0 {
			t.Logf("total unpolled loops flagged: %d", unpolledCount)
		}
		for _, name := range slices.Sorted(maps.Keys(allowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no unpolledLoopAllowlist entry", name)
			}
		}
	})
}

// dynamicValueSliceAllowlist lists non-test functions outside internal/storage whose dynamic
// make([]storage.Value, ...) calls have been audited for MaxValueSliceLen and upfront-alloc caps.
var dynamicValueSliceAllowlist = map[string]string{
	"ekuma.VM.objectOfUnpolled":                "context-free ValueOf bounded by maxValueElements",
	"ekuma.VM.objectOfPolled":                  "bounded by maxValueElements",
	"ekuma.VM.mapProperties":                   "bounded by maxValueElements",
	"collection.Table.Keys":                    "bounded by collection.MaxEntries",
	"engine.ExecutionContext.TakeValueScratch": "scratch pool bounded by caller <= MaxValueSliceLen",
	"engine.newGenerator":                      "bounded by bytecode register count (fp.Nregs()+1 <= 65536)",
	"engine.agent.growStack":                   "VM value stack growth bounded by maxStack",
	"engine.agent.releaseStack":                "VM value stack shrink bounded by ag.sp+stackHeadroom",
	"engine.agent.exec":                        "simple-new wrapper bounded by MaxInlineObjectValues",
	"engine.ExecutionContext.linkFunc":         "template literal cooked/raw slices bounded by parser AST",
	"engine.ExecutionContext.indexString":      "bounded by indexStringCount (1024)",
	"builtin/intl.localeGetWeekInfo":           "bounded by <= 7 weekday entries",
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

	// internal/storage
	"storage.ArrayBuilder.appendSlow":        "guarded by n < PollChunk and n < MaxPresizedElems",
	"storage.RealmPart.PrependElements":      "guarded by n <= PollChunk && k <= PollChunk",
	"storage.Object.removeFirstElement":      "guarded by n < shiftCopyElems",
	"storage.RealmPart.CopyElementsSpliced":  "guarded by newLen <= MaxInlineObjectValues",
	"storage.RealmPart.spliceInts":           "else branch guarded by len(tail) <= PollChunk",
	"storage.RealmPart.spliceNums":           "else branch guarded by len(tail) <= PollChunk",
	"storage.RealmPart.spliceBoxed":          "else branch guarded by n-start-del <= PollChunk and k <= PollChunk",
	"storage.spareWrite.release":             "defer cleanup on interruption unwind",
	"storage.RealmPart.NewArrayCopyOfLength": "called only with n <= MaxInlineObjectValues (16)",
	"storage.Poller.CopyBufferBytes":         "guarded by n <= PollChunk or chunked loop at PollChunk with p.Poll()",
	"storage.readBytes":                      "private chunk helper called only from CopyBufferBytes with len(dst) <= PollChunk",
	"storage.copyWithOneShared":              "private chunk helper called only from CopyBufferBytes with n <= PollChunk",
	"storage.writeBytes":                     "private chunk helper called only from CopyBufferBytes with len(src) <= PollChunk",
	"storage.copyWithin":                     "private chunk helper called only from CopyBufferBytes with n <= PollChunk",
	"storage.NewBigIntFromWords":             "copies inline BigInt magnitude of at most BigIntInlineWords+1 words",
	"storage.Value.AccumulateBigInt":         "copies inline BigInt magnitude of at most BigIntInlineWords+1 words",
	"storage.StringBuf.growDouble":           "called only when cap(b.buf) < maxDoubleCap (1<<20 == PollChunk)",
	"storage.PropCache.RememberRead":         "clears fixed-size inline cache map (len < 64)",
	"storage.NewObjectLit":                   "copies at most maxInstanceSlots (16) slots",
	"storage.Copy":                           "polled bulk copy helper itself; final copy has len <= PollChunk",
	"storage.copyWithinPolled":               "polled bulk copyWithin helper itself; each copy has len <= PollChunk",
	"storage.Object.TakeDataProperties":      "guarded by ne <= PollChunk and non-private shared shape count (<= PrivateShapeThreshold)",
	"storage.RealmPart.CloneOrdinaryObject":  "guarded by ne <= PollChunk and non-private shared shape count (<= PrivateShapeThreshold)",
	"storage.RealmPart.PlainEnumerableOwn":   "non-private shared shape count (<= PrivateShapeThreshold)",
	"storage.Shape.AppendEnumerableKeys":     "called only on shared shapes (<= PrivateShapeThreshold or fixed built-ins)",
	"storage.Object.compactUnpolled":         "called only from shareShape during FinishBuiltins realm initialization",
	"storage.SortUint32":                     "clears fixed 1<<16 radix histogram slice",
	"storage.Object.leaveElems":              "pinnedElems is set only on bounded inline/combined storage (<= PollChunk)",
	"storage.Object.removeSlot":              "called only when deleting from non-private shared shapes (<= PrivateShapeThreshold)",
	"storage.appendValueSlow":                "AppendValue slow growth bounded by maxDenseValueSliceLen without poller parameter",
	"storage.dequeBuf.grow":                  "string concat deque buffer bounded by MaxStringLength without poller field",
	"storage.dequeBuf.Prepend":               "string concat deque buffer bounded by MaxStringLength without poller field",
	"storage.dequeBuf.Append":                "string concat deque buffer bounded by MaxStringLength without poller field",
	"storage.dequeBuf.Wrap":                  "string concat deque buffer bounded by MaxStringLength without poller field",
	"storage.Truncated":                      "generic slice tail-zeroing helper used across bounded callers",
	"storage.Object.leaveSlots":              "reachable from context-free VM.ValueOf; clears detached slot storage",
	"storage.Object.appendNum":               "guarded by n < PollChunk; larger growths use appendPolled and shared copies use Copy",

	// internal/collection
	"collection.Table.resizeSmall":   "bounded by blockSize (128)",
	"collection.Table.resizeStorage": "block pointer slice bounded by maxEntries/blockSize (1<<17 << PollChunk); small bounded by blockSize (128)",
	"collection.Table.trimBlocks":    "block pointer slice bounded by maxEntries/blockSize (1<<17 << PollChunk)",

	// internal/compiler
	"compiler.trimChunks":      "defer scratch cleanup in putScratch; chunk pointer slice has len <= maxFreeChunks",
	"compiler.scratch.trim":    "defer scratch cleanup in putScratch; s.syms guarded by keepMaps and s.fns bounded by function nesting",
	"compiler.trimBufs":        "defer scratch cleanup in putScratch; buffer list bounded by function nesting depth",
	"compiler.fn.promoteCands": "defer cleanup clearing s.runs on unwind",
	"compiler.fn.finish":       "map clears guarded by keepMaps(n, f.mapsPeak)",

	// internal/parser
	"parser.kept":       "guarded by cap(list) <= maxFreeList",
	"parser.keptScopes": "scope pool bounded by parser nesting depth",

	// internal/engine
	"engine.ExecutionContext.PutValueScratch":     "guarded by cap(buf) <= maxValueScratchCap",
	"engine.ExecutionContext.TransferArrayBuffer": "chunked loop at storage.PollChunk with cx.Poll()",
	"engine.sizedCache.add":                       "bounded by fixed cache maxEntries",
	"engine.generator.closeUpvals":                "unwind/close cleanup of a generator's open upvalues; cannot interrupt mid-close",
	"engine.agent.releaseStack":                   "guarded by ag.sp+stackHeadroom <= maxIdleStack (1<<16 << PollChunk)",
	"engine.agent.clearStale":                     "exit/unwind cleanup; ag.frames bounded by maxFrames (10000)",
	"engine.agent.appendFrame":                    "bounded by maxFrames (10000)",
	"engine.CopyWithin":                           "polled bulk CopyWithin helper itself; each copy has len <= storage.PollChunk",
	"engine.ExecutionContext.sortIndexKeys":       "clears fixed 1<<16 radix histogram slice",
	"engine.agent.findUpval":                      "in-place copy guarded by len(ag.openUpvals)-i <= storage.PollChunk; larger shifts stage with storage.Copy",

	// internal/json
	"json.releaseScratch":        "guarded by cap(s) <= maxRetainedScratch (1<<16 << PollChunk)",
	"json.Stringifier.stringify": "defer cleanup when cap(w.stack) <= maxRetainedScratch (1<<16)",
	"json.writer.rotateTail":     "guarded by <= storage.PollChunk or chunked at storage.PollChunk with w.cx.Poll()",

	// internal/unorm
	"unorm.growNormChars":     "chunked loop at pollRunes with poller.Poll()",
	"unorm.countingSortBlock": "bounded by orderSortBlock (4096)",
	"unorm.symMergePolled":    "chunked loops at pollRunes with poller.Poll()",

	// internal/builtin
	"builtin.insertionSort":          "called only on small merge-sort runs (<= mergeSortMinRun)",
	"builtin.truncateBigIntBits":     "bounded by maxBigIntBits/bits.UintSize (16384 << PollChunk)",
	"builtin.matchBatch.appendMatch": "tail copy after poll.Interval-chunked loop (len <= poll.Interval)",
	"builtin.copyASCIIString":        "called only on stack buffers <= chunkSize (4096)",
	"builtin.fillASCIIBytes":         "called only on stack buffers <= chunkSize (4096)",
	"builtin.readElements":           "private chunk helper called only from snapshotElements with len(dst) <= storage.PollChunk",
	"builtin.fillRange":              "inside lockedRuns callback; pattern length <= poll.Interval*8 (<= 128 KiB << PollChunk)",
	"builtin.copyConverted":          "called only inside lockedRuns callback with n <= poll.Interval",
	"builtin.fillElements":           "called only from fillRange with len(b) <= poll.Interval*8 (<= 128 KiB << PollChunk)",

	// internal/localetag
	"localetag.lowerPolled": "guarded by len(s) <= pollStep || poller == nil",

	// internal/intl & internal/builtin/intl
	"intl/locale.cloneStringsPolled":        "chunked loop at sortChunk (1<<14) with poller.Poll()",
	"intl/number.storeNumberFormatterCache": "clears fixed-size cache map (maxNumberFormatterCache)",
	"intl/date.storeGenerator":              "clears fixed-size cache map (maxGeneratorCache)",
	"intl/date.storeFormatCache":            "clears fixed-size cache map (maxFormatCache)",
	"intl/date.storeStyleFormatCache":       "clears fixed-size cache map (maxFormatCache)",
	"intl/date.storeSpecificZoneCache":      "clears fixed-size cache map (maxSpecificZoneCache)",
	"builtin/intl.createCollator":           "clears fixed-size realm cache map (maxCachedCollators)",
	"builtin/intl.asciiLower":               "guarded by len(s) <= chunk",
}

// TestDynamicValueSliceAndBulkBuiltinBoundary enforces that:
//  1. Dynamic make([]storage.Value, ...) allocations outside internal/storage go through checked
//     helpers (storage.MakeValues/MakeValuesCap, engine.MakeValues/MakeValuesCap/MakeValuesInitialCap)
//     or are explicitly audited in dynamicValueSliceAllowlist.
//  2. Direct copy(...) and clear(...) calls in JS-input-facing runtime packages operate on fixed
//     arrays, small constant slices, chunked slices (<= storage.PollChunk), or are explicitly
//     audited in bulkBuiltinAllowlist.
func TestDynamicValueSliceAndBulkBuiltinBoundary(t *testing.T) {
	checkAllPrograms(t, func(t *testing.T, prog *program) {

		var storageValueObj types.Object
		for _, p := range prog.pkgs {
			if p.path == storagePath {
				storageValueObj = p.pkg.Scope().Lookup("Value")
				break
			}
		}
		if storageValueObj == nil {
			t.Fatal("storage.Value not found")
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
			const maxSmall = int64(storage.PollChunk)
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
					// Check min(i+PollChunk, ...) or min(..., poll.Interval)
					if call, ok := ast.Unparen(se.High).(*ast.CallExpr); ok {
						if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
							if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "min" {
								for _, arg := range call.Args {
									if v, ok := constInt(p, arg); ok && v <= maxSmall {
										return true
									}
									if bin, ok := ast.Unparen(arg).(*ast.BinaryExpr); ok && bin.Op == token.ADD {
										if v, ok := constInt(p, bin.X); ok && v <= maxSmall {
											return true
										}
										if v, ok := constInt(p, bin.Y); ok && v <= maxSmall {
											return true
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
							// Allow small constant length/capacity make([]storage.Value, K).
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
								t.Errorf("%v: %s calls dynamic make([]storage.Value, ...); use engine.MakeValues*/storage.MakeValues* or allowlist", p.fset.Position(call.Pos()), owner)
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
			t.Logf("flagged dynamic make([]storage.Value): %d, bulk copy/clear: %d", makeCount, bulkCount)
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

// TestModuleRealmOwnershipBoundary checks that long-lived cached objects and capabilities on
// Module and moduleSCC (namespace, deferredNamespace, meta, topLevelCapability, extraCapabilities)
// are only written by their owning helpers and are always constructed in the owning module's own
// realm (ref.realm.context), never an arbitrary caller ExecutionContext.
func TestModuleRealmOwnershipBoundary(t *testing.T) {
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		executionContext := prog.typ(t, "ExecutionContext")
		realmContextField := prog.field(t, "realm", "context")
		refRealmField := prog.field(t, "scriptOrModule", "realm")
		moduleRefField := prog.field(t, "Module", "ref")

		type fieldRule struct {
			field  *types.Var
			what   string
			owners []string
		}
		rules := []fieldRule{
			{
				field:  prog.field(t, "Module", "namespace"),
				what:   "Module.namespace",
				owners: []string{"engine.Module.getNamespace"},
			},
			{
				field:  prog.field(t, "Module", "deferredNamespace"),
				what:   "Module.deferredNamespace",
				owners: []string{"engine.Module.getDeferredNamespace"},
			},
			{
				field:  prog.field(t, "Module", "meta"),
				what:   "Module.meta",
				owners: []string{"engine.ExecutionContext.importMeta"},
			},
			{
				field:  prog.field(t, "moduleSCC", "topLevelCapability"),
				what:   "moduleSCC.topLevelCapability",
				owners: []string{"engine.moduleSCC.promise", "engine.moduleSCC.mergeInto"},
			},
			{
				field:  prog.field(t, "moduleSCC", "extraCapabilities"),
				what:   "moduleSCC.extraCapabilities",
				owners: []string{"engine.moduleSCC.mergeInto", "engine.moduleSCC.resolve", "engine.moduleSCC.reject"},
			},
		}

		// isModuleRealmContext reports whether expr directly selects <mod>.ref.realm.context
		// (or &<mod>.ref.realm.context).
		isModuleRealmContext := func(p *checkedPackage, expr ast.Expr) bool {
			expr = ast.Unparen(expr)
			if u, ok := expr.(*ast.UnaryExpr); ok && u.Op == token.AND {
				expr = ast.Unparen(u.X)
			}
			selCtx, ok := expr.(*ast.SelectorExpr)
			if !ok || p.info.Uses[selCtx.Sel] != realmContextField {
				return false
			}
			selRealm, ok := ast.Unparen(selCtx.X).(*ast.SelectorExpr)
			if !ok || p.info.Uses[selRealm.Sel] != refRealmField {
				return false
			}
			selRef, ok := ast.Unparen(selRealm.X).(*ast.SelectorExpr)
			if !ok || p.info.Uses[selRef.Sel] != moduleRefField {
				return false
			}
			return true
		}

		// Helpers that construct cached namespaces and capabilities must take no *ExecutionContext
		// parameter so they cannot accidentally allocate in a caller's realm.
		contextFreeConstructors := map[string]bool{
			"engine.Module.getNamespace":         false,
			"engine.Module.getDeferredNamespace": false,
			"engine.Module.newNamespace":         false,
			"engine.moduleSCC.promise":           false,
		}
		mustReferenceRealmContext := map[string]bool{
			"engine.Module.newNamespace": false,
			"engine.moduleSCC.promise":   false,
		}

		used := make([]map[string]bool, len(rules))
		for i := range rules {
			used[i] = map[string]bool{}
		}
		var metaAssignChecked bool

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
					owner := shortOwner(&p, fn)
					if _, tracked := contextFreeConstructors[owner]; tracked {
						contextFreeConstructors[owner] = true
						fObj, _ := p.info.Defs[fn.Name].(*types.Func)
						if fObj != nil {
							sig := fObj.Signature()
							if r := sig.Recv(); r != nil && isType(r.Type(), executionContext) {
								t.Errorf("%v: %s must not take an ExecutionContext receiver", p.fset.Position(fn.Pos()), owner)
							}
							for v := range sig.Params().Variables() {
								if isType(v.Type(), executionContext) {
									t.Errorf("%v: %s must not take an ExecutionContext parameter %s", p.fset.Position(fn.Pos()), owner, v.Name())
								}
							}
						}
					}

					// Track local variables initialized directly from <mod>.ref.realm.context.
					realmCtxVars := map[types.Object]bool{}
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						switch n := n.(type) {
						case *ast.SelectorExpr:
							if _, tracked := mustReferenceRealmContext[owner]; tracked && isModuleRealmContext(&p, n) {
								mustReferenceRealmContext[owner] = true
							}
						case *ast.AssignStmt:
							if n.Tok == token.DEFINE && len(n.Lhs) == len(n.Rhs) {
								for i, lhs := range n.Lhs {
									if id, ok := ast.Unparen(lhs).(*ast.Ident); ok && isModuleRealmContext(&p, n.Rhs[i]) {
										if def := p.info.Defs[id]; def != nil {
											realmCtxVars[def] = true
										}
									}
								}
							}
							for i, lhs := range n.Lhs {
								sel, ok := ast.Unparen(lhs).(*ast.SelectorExpr)
								if !ok {
									continue
								}
								fieldObj := p.info.Uses[sel.Sel]
								for ri, r := range rules {
									if fieldObj != r.field {
										continue
									}
									if slices.Contains(r.owners, owner) {
										used[ri][owner] = true
									} else {
										t.Errorf("%v: %s writes %s directly (must use module realm owner)", p.fset.Position(sel.Pos()), owner, r.what)
									}
									// For Module.meta, verify the RHS constructs the object via the module's own realm context.
									if r.what == "Module.meta" && i < len(n.Rhs) {
										metaAssignChecked = true
										call, ok := ast.Unparen(n.Rhs[i]).(*ast.CallExpr)
										if !ok {
											t.Errorf("%v: %s assigns Module.meta from non-call expression", p.fset.Position(n.Rhs[i].Pos()), owner)
											continue
										}
										callSel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
										if !ok {
											t.Errorf("%v: %s assigns Module.meta from non-method call", p.fset.Position(call.Pos()), owner)
											continue
										}
										recv := ast.Unparen(callSel.X)
										recvOK := isModuleRealmContext(&p, recv)
										if !recvOK {
											if id, ok := recv.(*ast.Ident); ok {
												recvOK = realmCtxVars[p.info.Uses[id]]
											}
										}
										if !recvOK {
											t.Errorf("%v: %s must construct Module.meta using m.ref.realm.context, not caller context", p.fset.Position(call.Pos()), owner)
										}
									}
								}
							}
						}
						return true
					})
				}
			}
		}

		for ri, r := range rules {
			for _, owner := range r.owners {
				if !used[ri][owner] {
					t.Errorf("%s needs no %s write allowlist entry", owner, r.what)
				}
			}
		}
		for name, seen := range contextFreeConstructors {
			if !seen {
				t.Errorf("expected context-free constructor %s was not found", name)
			}
		}
		for name, seen := range mustReferenceRealmContext {
			if !seen {
				t.Errorf("expected %s to reference module ref.realm.context", name)
			}
		}
		if !metaAssignChecked {
			t.Error("expected Module.meta assignment was not found")
		}
	})
}

// TestCompilerImportBoundary enforces that internal/compiler does not depend (directly or
// transitively) on internal/storage or internal/engine.
func TestCompilerImportBoundary(t *testing.T) {
	const compilerPath = modulePath + "/internal/compiler"
	forbidden := map[string]bool{
		storagePath: true,
		enginePath:  true,
	}
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var compilerPkg *types.Package
		for i := range prog.pkgs {
			if prog.pkgs[i].path == compilerPath {
				compilerPkg = prog.pkgs[i].pkg
				break
			}
		}
		if compilerPkg == nil {
			t.Fatalf("package %s not found", compilerPath)
		}
		visited := map[*types.Package]bool{}
		var walk func(pkg *types.Package)
		walk = func(pkg *types.Package) {
			for _, imp := range pkg.Imports() {
				if visited[imp] {
					continue
				}
				visited[imp] = true
				if forbidden[imp.Path()] {
					t.Errorf("%s imports forbidden package %s (via %s)", compilerPath, imp.Path(), pkg.Path())
				}
				walk(imp)
			}
		}
		walk(compilerPkg)
	})
}

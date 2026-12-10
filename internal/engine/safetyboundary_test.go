// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package engine_test

import (
	"go/ast"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"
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

// nilPollAllowlist lists non-test functions that intentionally pass nil to a poll func()
// parameter on bounded inputs or as unpolled convenience wrappers.
var nilPollAllowlist = map[string]string{
	"xstrings.ToUpperCase":                           "unpolled convenience wrapper",
	"xstrings.TrimWhiteSpace":                        "unpolled convenience wrapper",
	"wtf8.MapWellFormed":                             "unpolled convenience wrapper",
	"wtf8.IsWellFormed":                              "unpolled convenience wrapper",
	"wtf8.ToValidUTF8":                               "unpolled convenience wrapper",
	"storage.displayBigInt":                          "bounded to maxDisplayBigIntBits",
	"storage.IsCanonicalNumericString":               "bounded numeric property key string",
	"srcpos.Table.Position":                          "unpolled convenience wrapper",
	"srcpos.Table.SourceLine":                        "unpolled convenience wrapper",
	"bytecode.Func.Position":                         "unpolled convenience wrapper",
	"compiler.CompileConservativeScript":             "unpolled convenience wrapper",
	"temporal.SystemTimeZone":                        "bounded host time zone identifier",
	"intl/locale.Tag.Canonicalize":                   "unpolled convenience wrapper",
	"intl/locale.RegionOfSubdivision":                "bounded subdivision identifier",
	"intl/locale.BestAvailableLocale":                "unpolled convenience wrapper",
	"intl/locale.Matcher.Match":                      "unpolled convenience wrapper",
	"intl/locale.SupportedLocales":                   "unpolled convenience wrapper",
	"intl/locale.ResolveLocale":                      "unpolled convenience wrapper",
	"intl/locale.CollationsOf":                       "unpolled convenience wrapper",
	"intl/locale.NumberingSystemsOf":                 "unpolled convenience wrapper",
	"intl/list.Formatter.Format":                     "unpolled convenience wrapper",
	"intl/collate.Collator.Compare":                  "unpolled convenience wrapper",
	"intl/plural.Select":                             "unpolled convenience wrapper",
	"intl/number.FromInteger":                        "unpolled convenience wrapper",
	"intl/number.newDecimal":                         "bounded float decimal value",
	"intl/number.Digits.FormatToString":              "unpolled convenience wrapper",
	"intl/number.String":                             "unpolled convenience wrapper",
	"intl/number.Transliterate":                      "unpolled convenience wrapper",
	"intl/number.PluralFormatter.FormatWithIdentity": "bounded plural number format",
	"localetag.Parse":                                "unpolled convenience wrapper",
	"localetag.IsType":                               "unpolled convenience wrapper",
	"localetag.LanguageID.String":                    "unpolled convenience wrapper",
	"localetag.Tag.String":                           "unpolled convenience wrapper",
	"collection.Table.Next":                          "unpolled convenience wrapper",
	"intl/duration.decimal":                          "bounded duration decimal value",
	"intl/duration.Formatter.formatNumeric":          "bounded duration numeric field",
	"intl/duration.Formatter.Format":                 "bounded duration numeric field",
	"icutest.identicalOrder":                         "ICU conformance test harness",
	"icutest.runLocaleMatcher":                       "ICU conformance test harness",
	"icutest.matcherGroup.inputs":                    "ICU conformance test harness",
	"icutest.matcherLocaleList":                      "ICU conformance test harness",
}

// TestNoNilPoll checks that non-test code does not pass literal nil to a poll func()
// parameter unless explicitly allowlisted, preventing uninterruptible loops on large inputs.
func TestNoNilPoll(t *testing.T) {
	prog := checkProgram(t, "../../...")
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
						if param.Name() != "poll" {
							continue
						}
						psig, ok := param.Type().Underlying().(*types.Signature)
						if !ok || psig.Params().Len() != 0 || psig.Results().Len() != 0 {
							continue
						}
						if p.info.Types[call.Args[i]].IsNil() {
							if nilPollAllowlist[owner] != "" {
								usedAllow[owner] = true
							} else {
								t.Errorf("%v: %s passes nil to poll parameter", p.fset.Position(call.Args[i].Pos()), owner)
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
	"datetime.DaysInYear":                                 "bounded by maxExactInt",
	"datetime.WeekDay":                                    "bounded by maxExactInt",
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

// pinnedGlobalSlotsUsers lists the engine functions that inspect storage.PinnedGlobalSlots
// directly to resolve pending built-in globals. Fast-path guards outside storage should use
// storage.Object predicates (HasSpecialNamedProperties, IsPlainFieldTarget, etc.) instead.
var pinnedGlobalSlotsUsers = map[string]string{
	"engine.ExecutionContext.QueryOwnProperty":  "resolves pending built-in globals",
	"engine.ExecutionContext.getOwnProperty":    "resolves pending built-in globals",
	"engine.ExecutionContext.HasOwnProperty":    "checks pending built-in globals",
	"engine.ExecutionContext.getProp":           "resolves pending built-in globals on lookup",
	"engine.ExecutionContext.DeleteProp":        "clears pending built-in globals on delete",
	"engine.ExecutionContext.OwnKeys":           "includes pending built-in globals in own keys",
	"engine.ExecutionContext.PreventExtensions": "accounts for pending built-in globals",
}

// TestObjectExoticGuardBoundary checks that direct checks of storage.PinnedGlobalSlots outside
// internal/storage are restricted to the pending-global resolution hooks in props.go, so new
// fast paths use unified Object predicates instead of hand-rolling flag checks.
func TestObjectExoticGuardBoundary(t *testing.T) {
	prog := checkProgram(t, "../../...")
	var pinnedConst types.Object
	for _, p := range prog.engine {
		if p.path == storagePath {
			pinnedConst = p.pkg.Scope().Lookup("PinnedGlobalSlots")
			break
		}
	}
	if pinnedConst == nil {
		t.Fatal("PinnedGlobalSlots not found")
	}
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
					if !ok || used(p.info.Uses[id]) != pinnedConst {
						return true
					}
					if pinnedGlobalSlotsUsers[owner] != "" {
						usedAllow[owner] = true
					} else {
						t.Errorf("%v: %s checks PinnedGlobalSlots directly; use a storage.Object predicate", p.fset.Position(id.Pos()), owner)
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
	"builtin.uriDecode":   "shrinking URI decoder bounded by input length (<= MaxStringLength)",
	"builtin.unescape":    "shrinking unescape decoder bounded by input length (<= MaxStringLength)",
	"json.Parser.buf":     "reusable JSON string buffer bounded by input length and released via Buffer.Release",
	"json.writer.newline": "bounded indentation cache for nesting depth and <= 10-unit gap",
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
	"engine.agent.execFast":                      "bytecode fast path yields to exec on backedge interrupts and bounds inline OpInstanceof walk to PollInterval",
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
		"Pacer.Step",
		"Pacer.Steps",
		"ExecutionContext.proxyEnter",
	} {
		for _, obj := range prog.function(t, name) {
			pollFuncs[used(obj)] = true
		}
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

// narrowingIntAllowlist lists non-test functions in internal/builtin/... and ekuma whose explicit
// int(int64|uint64|uint32) or uint(int64|uint64) conversions have been verified against explicit
// bounds that fit within 32-bit int/uint on GOARCH=386 and GOOS=js GOARCH=wasm.
var narrowingIntAllowlist = map[string]string{
	"builtin.arrayMap":              "clamped to min(l.n, int64(storage.ElementCount(...))), an int",
	"builtin.arrayFilter":           "clamped to min(l.n, int64(storage.ElementCount(...))), an int",
	"builtin.arraySort":             "clamped to min(n, int64(storage.ElementCount(...))), an int",
	"builtin.writeSeparators":       "checked count <= int64(b.Limit) (<= MaxStringLength)",
	"builtin.flattenIntoArray":      "clamped to [1, storage.PollInterval]",
	"builtin.newFlatCollector":      "clamped to max(min(l, int64(storage.ElementCount(...)), maxArrayFromPresize), 8), an int",
	"builtin.arrayBufferResize":     "checked n <= int64(b.MaxByteLength()) (<= MaxBufferLength)",
	"builtin.sharedArrayBufferGrow": "checked n <= int64(b.MaxByteLength()) (<= MaxBufferLength)",
	"builtin.validateAtomicAccess":  "checked 0 <= i < int64(n) (typed array length <= MaxBufferLength)",
	"builtin.arrayToSorted":         "checked len(vals)+undefs <= maxDenseValueSliceLen (<= math.MaxInt)",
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
// uint(int64|uint64) conversions in internal/builtin/... and ekuma are audited against 32-bit
// truncation and sign-wrap bugs.
func TestNarrowingIntConversions(t *testing.T) {
	prog := checkProgram(t, "../../...")
	usedAllow := map[string]bool{}
	for _, p := range prog.pkgs {
		if p.path != modulePath && p.path != modulePath+"/internal/builtin" && !strings.HasPrefix(p.path, modulePath+"/internal/builtin/") {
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
	"engine.ExecutionContext.HostBigInt":      "checked wrapper: calls CheckBigIntBits or panics above MaxBigIntBits",
	"engine.ExecutionContext.makeBigIntInto":  "calls CheckBigIntBits before NewBigIntFromWords or AccumulateBigInt",
	"engine.ExecutionContext.addSubBigInts":   "calls CheckBigIntBits before NewBigInt",
	"engine.ExecutionContext.mulBigInts":      "returns 0n or calls CheckBigIntBits before NewBigInt",
	"engine.ExecutionContext.ToBigInt":        "returns 0n/1n for booleans or StringToBigInt bounded by MaxBigIntBits",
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

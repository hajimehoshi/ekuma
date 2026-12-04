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
	pkg := strings.TrimPrefix(p.path, modulePath+"/")
	pkg = strings.TrimPrefix(pkg, "internal/")
	if r := f.Signature().Recv(); r != nil {
		return pkg + "." + namedType(r.Type()).Obj().Name() + "." + f.Name()
	}
	return pkg + "." + f.Name()
}

// nilPollAllowlist lists non-test functions that intentionally pass nil to a poll func()
// parameter on bounded inputs or as unpolled convenience wrappers.
var nilPollAllowlist = map[string]string{
	"xstrings.ToUpperCase":                  "unpolled convenience wrapper",
	"storage.displayBigInt":                 "bounded to maxDisplayBigIntBits",
	"storage.IsCanonicalNumericString":      "bounded numeric property key string",
	"compiler.CompileScript":                "unpolled convenience wrapper",
	"compiler.CompileConservativeScript":    "unpolled convenience wrapper",
	"temporal.SystemTimeZone":               "bounded host time zone identifier",
	"intl/locale.Tag.Canonicalize":          "unpolled convenience wrapper",
	"intl/collate.Collator.Compare":         "unpolled convenience wrapper",
	"intl/number.roundedToNumber":           "bounded formatted decimal digits",
	"intl/duration.Formatter.formatNumeric": "bounded duration numeric field",
	"intl/duration.Formatter.Format":        "bounded duration numeric field",
	"icutest.identicalOrder":                "ICU conformance test harness",
	"icutest.runLocaleMatcher":              "ICU conformance test harness",
	"icutest.matcherGroup.inputs":           "ICU conformance test harness",
	"icutest.matcherLocaleList":             "ICU conformance test harness",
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
	"datetime.modulo":                                     "bounded by maxExactInt",
	"datetime.clockFields":                                "bounded by maxExactInt",
	"datetime.DaysInYear":                                 "bounded by maxExactInt",
	"datetime.WeekDay":                                    "bounded by maxExactInt",
	"datetime.HourFromTime":                               "bounded by maxTime",
	"datetime.MinFromTime":                                "bounded by maxTime",
	"datetime.SecFromTime":                                "bounded by maxTime",
	"datetime.locationZone.Offset":                        "bounded by maxTime",
	"engine.ExecutionContext.Wait":                        "bounded wait timeout",
	"engine.ExecutionContext.suspend":                     "bounded wait timeout",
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

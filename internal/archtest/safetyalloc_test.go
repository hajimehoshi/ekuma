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

// rawStringBuilderAllowlist lists non-test functions and struct fields in checked packages
// that intentionally instantiate a raw strings.Builder instead of poll.StringBuilder.
var rawStringBuilderAllowlist = map[string]string{
	"wtf8.Builder.sb": "backing builder wrapped by LimitedBuilder with explicit chargeGrowth",
}

func isRawStringBuilderType(t types.Type, rawBld types.Object) bool {
	if t == nil {
		return false
	}
	for {
		switch u := types.Unalias(t).(type) {
		case *types.Array:
			t = u.Elem()
		case *types.Slice:
			t = u.Elem()
		case *types.Named:
			return u.Obj() == rawBld
		default:
			return false
		}
	}
}

// TestChargedStringBuilders checks that functions and types in internal/builtin/...,
// internal/runtime/internal/heap, and internal/wtf8 do not instantiate raw strings.Builder
// outside an explicit allowlist, ensuring string construction uses poll.StringBuilder so
// capacity-doubling growth is charged to the active poller.
func TestChargedStringBuilders(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var rawBld types.Object
		for _, p := range prog.pkgs {
			for _, imp := range p.pkg.Imports() {
				if imp.Path() == "strings" {
					rawBld = imp.Scope().Lookup("Builder")
					break
				}
			}
			if rawBld != nil {
				break
			}
		}
		if rawBld == nil {
			t.Fatal("strings.Builder not found")
		}

		usedAllow := map[string]bool{}
		report := func(p *checkedPackage, pos ast.Node, owner string) {
			if rawStringBuilderAllowlist[owner] != "" {
				usedAllow[owner] = true
				return
			}
			t.Errorf("%v: %s instantiates raw strings.Builder; use poll.StringBuilder", p.fset.Position(pos.Pos()), owner)
		}

		for _, p := range prog.pkgs {
			pkgRel := strings.TrimPrefix(p.path, modulePath+"/internal/")
			if pkgRel != "builtin" && !strings.HasPrefix(pkgRel, "builtin/") &&
				pkgRel != "runtime/internal/heap" && pkgRel != "wtf8" {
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
										if !isRawStringBuilderType(p.info.TypeOf(f.Type), rawBld) {
											continue
										}
										if len(f.Names) == 0 {
											owner := pkgRel + "." + s.Name.Name + ".strings.Builder"
											report(&p, f.Type, owner)
											continue
										}
										for _, name := range f.Names {
											owner := pkgRel + "." + s.Name.Name + "." + name.Name
											report(&p, name, owner)
										}
									}
								} else if isRawStringBuilderType(p.info.TypeOf(s.Type), rawBld) {
									owner := pkgRel + "." + s.Name.Name
									report(&p, s, owner)
								}
							case *ast.ValueSpec:
								for _, name := range s.Names {
									if obj := p.info.Defs[name]; obj != nil {
										if isRawStringBuilderType(obj.Type(), rawBld) {
											owner := pkgRel + "." + name.Name
											report(&p, name, owner)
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
										if isRawStringBuilderType(obj.Type(), rawBld) {
											report(&p, name, owner)
										}
									}
								}
							case *ast.CompositeLit:
								if isRawStringBuilderType(p.info.TypeOf(n), rawBld) {
									report(&p, n, owner)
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
								if isRawStringBuilderType(p.info.TypeOf(n.Args[0]), rawBld) {
									report(&p, n, owner)
								}
							case *ast.StructType:
								if n.Fields != nil {
									for _, f := range n.Fields.List {
										if isRawStringBuilderType(p.info.TypeOf(f.Type), rawBld) {
											report(&p, f.Type, owner)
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
		for _, name := range slices.Sorted(maps.Keys(rawStringBuilderAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no rawStringBuilderAllowlist entry", name)
			}
		}
	})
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
		"parser", "compiler", "regexp", "numconv",
		"json", "temporal", "datetime", "modulegraph":
		return true
	}
	return strings.HasPrefix(rel, "intl/")
}

// TestBoundedBulkStdlibCalls checks that JS-input-facing runtime packages do not call unbounded
// O(N) stdlib functions, pre-allocating Grow methods, or dynamic strings.Builder.WriteString
// directly without an audited //ekuma:bounded-stdlib or //ekuma:bounded-chunk directive.
func TestBoundedBulkStdlibCalls(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var dirs *directiveIndex
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !isBulkStdlibTargetPkg(p.path) {
				continue
			}
			if dirs == nil {
				dirs = newDirectiveIndex(p.fset)
			}
			for _, file := range p.files {
				dirs.addFile(file)
			}
		}
		if dirs == nil {
			return
		}
		chunkAcc := newChunkAccountingChecker(t, prog)
		checkBoundedBulkStdlibCalls(t, prog, dirs, chunkAcc, true)
		dirs.reportErrors(t, dirBoundedStdlib)
	})
}

func checkBoundedBulkStdlibCalls(t *testing.T, prog *program, dirs *directiveIndex, chunkAcc *chunkAccountingChecker, report bool) {
	t.Helper()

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
		"strings.Builder": {"Grow": true, "WriteString": true},
		"bytes.Buffer":    {"Grow": true},
		"math/big.Int": {
			"Lsh": true, "Rsh": true, "Mul": true, "Quo": true, "Rem": true, "QuoRem": true,
			"Div": true, "Mod": true, "Exp": true, "And": true, "Or": true, "Xor": true, "AndNot": true,
			"Text": true, "SetString": true,
		},
	}

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isBulkStdlibTargetPkg(p.path) {
			continue
		}
		roTables := collectReadOnlyPkgTables(p)
		onceOnly := collectOnceOnlyFuncs(p)

		constInt := func(expr ast.Expr) (int64, bool) {
			if expr == nil {
				return 0, false
			}
			tv, ok := p.info.Types[expr]
			if !ok || tv.Value == nil || tv.Value.Kind() != constant.Int {
				return 0, false
			}
			return constant.Int64Val(tv.Value)
		}

		isSmallTableOrConst := func(expr ast.Expr, limit int64) bool {
			expr = ast.Unparen(expr)
			if isBoundedSpanType(p.info.TypeOf(expr)) {
				return true
			}
			if tv, ok := p.info.Types[expr]; ok && tv.Value != nil && tv.Value.Kind() == constant.String && int64(len(constant.StringVal(tv.Value))) <= limit {
				return true
			}
			if n, ok := compositeLitLen(p, expr); ok && n <= limit {
				return true
			}
			if t := p.info.TypeOf(expr); t != nil {
				t = types.Unalias(t)
				if ptr, ok := t.(*types.Pointer); ok {
					t = types.Unalias(ptr.Elem())
				}
				if arr, ok := t.(*types.Array); ok && arr.Len() <= limit {
					return true
				}
			}
			if id, ok := expr.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok {
					if n, ok := roTables[v]; ok && n <= limit {
						return true
					}
				}
			}
			return false
		}

		var isBoundedIntArg func(expr ast.Expr, limit int64, blockVars map[*types.Var]ast.Expr, depth int) bool
		isBoundedIntArg = func(expr ast.Expr, limit int64, blockVars map[*types.Var]ast.Expr, depth int) bool {
			if expr == nil || depth > 4 {
				return false
			}
			expr = ast.Unparen(expr)
			if v, ok := constInt(expr); ok && v >= 0 && v <= limit {
				return true
			}
			if id, ok := expr.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok && blockVars[v] != nil {
					return isBoundedIntArg(blockVars[v], limit, blockVars, depth+1)
				}
			}
			if call, ok := expr.(*ast.CallExpr); ok {
				if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
					if bi, ok := p.info.Uses[id].(*types.Builtin); ok {
						switch bi.Name() {
						case "min":
							for _, arg := range call.Args {
								if isBoundedIntArg(arg, limit, blockVars, depth+1) {
									return true
								}
							}
						case "len":
							if len(call.Args) == 1 && isSmallTableOrConst(call.Args[0], limit) {
								return true
							}
						}
					}
				}
			}
			return false
		}

		isChunkArg := func(expr ast.Expr, limit int64, blockVars map[*types.Var]ast.Expr, rangePairs map[*types.Var]*types.Var, chunkVars map[*types.Var]bool) bool {
			expr = ast.Unparen(expr)
			if isSmallTableOrConst(expr, limit) {
				return true
			}
			// Unwrap string(...) or wtf8.String(...) conversions around chunk expressions.
			if call, ok := expr.(*ast.CallExpr); ok && len(call.Args) == 1 && p.info.Types[call.Fun].IsType() {
				expr = ast.Unparen(call.Args[0])
				if isSmallTableOrConst(expr, limit) {
					return true
				}
			}
			if id, ok := expr.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok {
					if chunkVars[v] {
						return true
					}
					if blockVars[v] != nil {
						expr = ast.Unparen(blockVars[v])
					}
				}
			}
			se, ok := expr.(*ast.SliceExpr)
			if !ok {
				return false
			}
			if isSmallTableOrConst(se.X, limit) {
				return true
			}
			if xid, ok := ast.Unparen(se.X).(*ast.Ident); ok {
				if xv, ok := p.info.Uses[xid].(*types.Var); ok && chunkVars[xv] {
					return true
				}
			}
			if se.High == nil {
				return false
			}
			if se.Low == nil {
				return isBoundedIntArg(se.High, limit, blockVars, 0)
			}
			// Check s[start:end] where (start, end) came from poll.Ranges(..., chunk)
			// or end = min(start+K, ...).
			if loID, ok := ast.Unparen(se.Low).(*ast.Ident); ok {
				if loVar, ok := p.info.Uses[loID].(*types.Var); ok {
					if hiID, ok := ast.Unparen(se.High).(*ast.Ident); ok {
						if hiVar, ok := p.info.Uses[hiID].(*types.Var); ok {
							if rangePairs[loVar] == hiVar {
								return true
							}
						}
					}
					// Check hi = min(lo+K, ...) or lo+K.
					var checkOff func(e ast.Expr, d int) bool
					checkOff = func(e ast.Expr, d int) bool {
						if e == nil || d > 4 {
							return false
						}
						e = ast.Unparen(e)
						if id, ok := e.(*ast.Ident); ok {
							if v, ok := p.info.Uses[id].(*types.Var); ok && blockVars[v] != nil {
								return checkOff(blockVars[v], d+1)
							}
						}
						if call, ok := e.(*ast.CallExpr); ok {
							if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
								if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "min" {
									for _, arg := range call.Args {
										if checkOff(arg, d+1) {
											return true
										}
									}
								}
							}
						}
						if bin, ok := e.(*ast.BinaryExpr); ok && bin.Op == token.ADD {
							matchesLo := func(side ast.Expr) bool {
								sid, ok := ast.Unparen(side).(*ast.Ident)
								return ok && p.info.Uses[sid] == loVar
							}
							if matchesLo(bin.X) && isBoundedIntArg(bin.Y, limit, blockVars, 0) {
								return true
							}
							if matchesLo(bin.Y) && isBoundedIntArg(bin.X, limit, blockVars, 0) {
								return true
							}
						}
						return false
					}
					if checkOff(se.High, 0) {
						return true
					}
				}
			}
			return false
		}

		for _, file := range p.files {
			if p.isValidationFile(file) || strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				if fn.Name.Name == "init" {
					continue
				}
				fnObj, _ := p.info.Defs[fn.Name].(*types.Func)
				if fnObj != nil && onceOnly[fnObj] {
					continue
				}
				owner := shortOwner(p, fn)

				var walkBlock func(stmts []ast.Stmt, parentVars map[*types.Var]ast.Expr, parentRanges map[*types.Var]*types.Var, parentChunks map[*types.Var]bool)
				checkExpr := func(root ast.Node, blockVars map[*types.Var]ast.Expr, rangePairs map[*types.Var]*types.Var, chunkVars map[*types.Var]bool) {
					if root == nil {
						return
					}
					ast.Inspect(root, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						if isSyncOnceCall(p, call) {
							return false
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
						const maxChunk = int64(poll.Chunk)
						const maxGrow = int64(poll.Interval)
						switch matched {
						case "(*strings.Builder).WriteString":
							if len(call.Args) == 1 && isChunkArg(call.Args[0], maxChunk, blockVars, rangePairs, chunkVars) {
								return true
							}
						case "(*strings.Builder).Grow", "(*bytes.Buffer).Grow":
							if len(call.Args) == 1 && isBoundedIntArg(call.Args[0], maxGrow, blockVars, 0) {
								return true
							}
						case "slices.Contains", "slices.Clone", "slices.Reverse", "slices.Sort", "slices.SortFunc", "slices.SortStableFunc":
							if len(call.Args) >= 1 && isChunkArg(call.Args[0], maxGrow, blockVars, rangePairs, chunkVars) {
								return true
							}
						case "slices.Equal", "slices.Compare":
							if len(call.Args) >= 2 && (isChunkArg(call.Args[0], maxGrow, blockVars, rangePairs, chunkVars) || isChunkArg(call.Args[1], maxGrow, blockVars, rangePairs, chunkVars)) {
								return true
							}
						case "strings.IndexByte", "strings.Index", "strings.IndexAny", "strings.LastIndex", "strings.LastIndexByte",
							"strings.Contains", "strings.ContainsAny", "strings.ContainsRune", "strings.Count",
							"strings.ToLower", "strings.ToUpper", "strings.ToValidUTF8", "strings.Clone",
							"strings.Trim", "strings.TrimSpace", "strings.TrimLeft", "strings.TrimRight",
							"bytes.IndexByte", "bytes.Index", "bytes.Count", "bytes.ToLower", "bytes.ToUpper", "bytes.Clone",
							"unicode/utf8.RuneCount", "unicode/utf8.RuneCountInString", "unicode/utf8.Valid", "unicode/utf8.ValidString":
							if len(call.Args) >= 1 && isChunkArg(call.Args[0], maxChunk, blockVars, rangePairs, chunkVars) {
								return true
							}
						case "bytes.Equal", "bytes.Compare":
							if len(call.Args) >= 2 && (isChunkArg(call.Args[0], maxChunk, blockVars, rangePairs, chunkVars) || isChunkArg(call.Args[1], maxChunk, blockVars, rangePairs, chunkVars)) {
								return true
							}
						}
						if dirs.consumeEnclosingStmt(file, dirBoundedStdlib, fn.Body, call) {
							return true
						}
						if dirs.consumeEnclosingStmt(file, dirBoundedChunk, fn.Body, call) {
							if report && chunkAcc != nil && !chunkAcc.isAccounted(fnObj) {
								t.Errorf("%v: %s uses //ekuma:bounded-chunk on %s without polling or cumulative work charging", p.fset.Position(call.Pos()), owner, matched)
							}
							return true
						}
						if report {
							t.Errorf("%v: %s calls bulk stdlib %s without //ekuma:bounded-stdlib", p.fset.Position(call.Pos()), owner, matched)
						}
						return true
					})
				}

				walkBlock = func(stmts []ast.Stmt, parentVars map[*types.Var]ast.Expr, parentRanges map[*types.Var]*types.Var, parentChunks map[*types.Var]bool) {
					blockVars := maps.Clone(parentVars)
					if blockVars == nil {
						blockVars = map[*types.Var]ast.Expr{}
					}
					rangePairs := maps.Clone(parentRanges)
					if rangePairs == nil {
						rangePairs = map[*types.Var]*types.Var{}
					}
					chunkVars := maps.Clone(parentChunks)
					if chunkVars == nil {
						chunkVars = map[*types.Var]bool{}
					}
					for _, stmt := range stmts {
						switch s := stmt.(type) {
						case *ast.AssignStmt:
							for _, rhs := range s.Rhs {
								checkExpr(rhs, blockVars, rangePairs, chunkVars)
							}
							if (s.Tok == token.DEFINE || s.Tok == token.ASSIGN) && len(s.Lhs) == len(s.Rhs) {
								for j, lhs := range s.Lhs {
									if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
										var v *types.Var
										if def, ok := p.info.Defs[id].(*types.Var); ok {
											v = def
										} else if use, ok := p.info.Uses[id].(*types.Var); ok {
											v = use
										}
										if v != nil {
											blockVars[v] = s.Rhs[j]
											if isChunkArg(s.Rhs[j], int64(poll.Chunk), blockVars, rangePairs, chunkVars) {
												chunkVars[v] = true
											} else {
												delete(chunkVars, v)
											}
										}
									}
								}
							}
						case *ast.RangeStmt:
							checkExpr(s.X, blockVars, rangePairs, chunkVars)
							bodyRanges := maps.Clone(rangePairs)
							bodyChunks := maps.Clone(chunkVars)
							// Detect range poll.Ranges(p, n, chunk) and range wtf8.Chunks(p, s, chunk).
							if call, ok := ast.Unparen(s.X).(*ast.CallExpr); ok {
								var cid *ast.Ident
								switch fun := ast.Unparen(call.Fun).(type) {
								case *ast.SelectorExpr:
									cid = fun.Sel
								case *ast.IndexExpr:
									if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
										cid = sel.Sel
									}
								case *ast.IndexListExpr:
									if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
										cid = sel.Sel
									}
								}
								if cid != nil {
									if fobj, ok := used(p.info.Uses[cid]).(*types.Func); ok && fobj.Pkg() != nil {
										if fobj.Pkg().Path() == modulePath+"/internal/poll" && fobj.Name() == "Ranges" && len(call.Args) == 3 {
											if isBoundedIntArg(call.Args[2], int64(poll.Chunk), blockVars, 0) {
												var kVar, vVar *types.Var
												if kid, ok := ast.Unparen(s.Key).(*ast.Ident); ok {
													if def, ok := p.info.Defs[kid].(*types.Var); ok {
														kVar = def
													} else if use, ok := p.info.Uses[kid].(*types.Var); ok {
														kVar = use
													}
												}
												if vid, ok := ast.Unparen(s.Value).(*ast.Ident); ok {
													if def, ok := p.info.Defs[vid].(*types.Var); ok {
														vVar = def
													} else if use, ok := p.info.Uses[vid].(*types.Var); ok {
														vVar = use
													}
												}
												if kVar != nil && vVar != nil {
													bodyRanges[kVar] = vVar
												}
											}
										} else if fobj.Pkg().Path() == modulePath+"/internal/wtf8" && fobj.Name() == "Chunks" && len(call.Args) == 3 {
											if isBoundedIntArg(call.Args[2], int64(poll.Chunk), blockVars, 0) {
												if kid, ok := ast.Unparen(s.Key).(*ast.Ident); ok {
													var kVar *types.Var
													if def, ok := p.info.Defs[kid].(*types.Var); ok {
														kVar = def
													} else if use, ok := p.info.Uses[kid].(*types.Var); ok {
														kVar = use
													}
													if kVar != nil {
														bodyChunks[kVar] = true
													}
												}
											}
										}
									}
								}
							}
							walkBlock(s.Body.List, blockVars, bodyRanges, bodyChunks)
						case *ast.ForStmt:
							if s.Init != nil {
								walkBlock([]ast.Stmt{s.Init}, blockVars, rangePairs, chunkVars)
							}
							checkExpr(s.Cond, blockVars, rangePairs, chunkVars)
							checkExpr(s.Post, blockVars, rangePairs, chunkVars)
							walkBlock(s.Body.List, blockVars, rangePairs, chunkVars)
						case *ast.IfStmt:
							if s.Init != nil {
								walkBlock([]ast.Stmt{s.Init}, blockVars, rangePairs, chunkVars)
							}
							checkExpr(s.Cond, blockVars, rangePairs, chunkVars)
							thenChunks := maps.Clone(chunkVars)
							elseChunks := maps.Clone(chunkVars)
							extractLenChunks := func(cond ast.Expr, positive bool, target map[*types.Var]bool) {
								var flatten func(e ast.Expr, op token.Token) []ast.Expr
								flatten = func(e ast.Expr, op token.Token) []ast.Expr {
									e = ast.Unparen(e)
									if bin, ok := e.(*ast.BinaryExpr); ok && bin.Op == op {
										return append(flatten(bin.X, op), flatten(bin.Y, op)...)
									}
									return []ast.Expr{e}
								}
								var parts []ast.Expr
								if positive {
									parts = flatten(cond, token.LAND)
								} else {
									parts = flatten(cond, token.LOR)
								}
								for _, part := range parts {
									bin, ok := ast.Unparen(part).(*ast.BinaryExpr)
									if !ok {
										continue
									}
									op := bin.Op
									if !positive {
										switch op {
										case token.LSS:
											op = token.GEQ
										case token.LEQ:
											op = token.GTR
										case token.GTR:
											op = token.LEQ
										case token.GEQ:
											op = token.LSS
										default:
											continue
										}
									}
									extractLenVar := func(e ast.Expr) *types.Var {
										call, ok := ast.Unparen(e).(*ast.CallExpr)
										if !ok || len(call.Args) != 1 {
											return nil
										}
										cid, ok := ast.Unparen(call.Fun).(*ast.Ident)
										if !ok {
											return nil
										}
										bi, ok := p.info.Uses[cid].(*types.Builtin)
										if !ok || bi.Name() != "len" {
											return nil
										}
										aid, ok := ast.Unparen(call.Args[0]).(*ast.Ident)
										if !ok {
											return nil
										}
										v, _ := p.info.Uses[aid].(*types.Var)
										return v
									}
									switch op {
									case token.LSS, token.LEQ:
										if v := extractLenVar(bin.X); v != nil {
											if bound, ok := constInt(bin.Y); ok && bound >= 0 && bound <= int64(poll.Chunk) {
												target[v] = true
											}
										}
									case token.GTR, token.GEQ:
										if v := extractLenVar(bin.Y); v != nil {
											if bound, ok := constInt(bin.X); ok && bound >= 0 && bound <= int64(poll.Chunk) {
												target[v] = true
											}
										}
									}
								}
							}
							extractLenChunks(s.Cond, true, thenChunks)
							walkBlock(s.Body.List, blockVars, rangePairs, thenChunks)
							if s.Else != nil {
								extractLenChunks(s.Cond, false, elseChunks)
								if blk, ok := s.Else.(*ast.BlockStmt); ok {
									walkBlock(blk.List, blockVars, rangePairs, elseChunks)
								} else {
									walkBlock([]ast.Stmt{s.Else}, blockVars, rangePairs, elseChunks)
								}
							}
							if len(s.Body.List) > 0 {
								switch last := s.Body.List[len(s.Body.List)-1].(type) {
								case *ast.ReturnStmt, *ast.BranchStmt:
									extractLenChunks(s.Cond, false, chunkVars)
								case *ast.ExprStmt:
									if call, ok := ast.Unparen(last.X).(*ast.CallExpr); ok {
										if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok && strings.HasPrefix(sel.Sel.Name, "Throw") {
											extractLenChunks(s.Cond, false, chunkVars)
										}
									}
								}
							}
						case *ast.BlockStmt:
							walkBlock(s.List, blockVars, rangePairs, chunkVars)
						case *ast.SwitchStmt:
							if s.Init != nil {
								walkBlock([]ast.Stmt{s.Init}, blockVars, rangePairs, chunkVars)
							}
							checkExpr(s.Tag, blockVars, rangePairs, chunkVars)
							walkBlock(s.Body.List, blockVars, rangePairs, chunkVars)
						case *ast.TypeSwitchStmt:
							if s.Init != nil {
								walkBlock([]ast.Stmt{s.Init}, blockVars, rangePairs, chunkVars)
							}
							checkExpr(s.Assign, blockVars, rangePairs, chunkVars)
							walkBlock(s.Body.List, blockVars, rangePairs, chunkVars)
						case *ast.CaseClause:
							for _, e := range s.List {
								checkExpr(e, blockVars, rangePairs, chunkVars)
							}
							walkBlock(s.Body, blockVars, rangePairs, chunkVars)
						case *ast.SelectStmt:
							walkBlock(s.Body.List, blockVars, rangePairs, chunkVars)
						case *ast.CommClause:
							checkExpr(s.Comm, blockVars, rangePairs, chunkVars)
							walkBlock(s.Body, blockVars, rangePairs, chunkVars)
						case *ast.LabeledStmt:
							walkBlock([]ast.Stmt{s.Stmt}, blockVars, rangePairs, chunkVars)
						default:
							checkExpr(stmt, blockVars, rangePairs, chunkVars)
						}
					}
				}
				walkBlock(fn.Body.List, nil, nil, nil)
			}
		}
	}
}

// TestWTF8StringConversions checks that dynamic wtf8.String(...) conversions outside
// internal/wtf8 either use safe wtf8 constructors or are annotated with //ekuma:bounded-wtf8.
// Compile-time constant strings that are valid UTF-8 are always allowed.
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

		var dirs *directiveIndex
		inspect := func(p *checkedPackage, file *ast.File, root ast.Node, node ast.Node, owner string) {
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
				if dirs.consumeEnclosingStmt(file, dirBoundedWTF8, root, call) {
					return true
				}
				t.Errorf("%v: %s converts %s directly to wtf8.String; use wtf8.FromASCII/FromValidUTF8/Buffer/Builder or annotate with //ekuma:bounded-wtf8",
					p.fset.Position(call.Pos()), owner, p.info.TypeOf(arg))
				return true
			})
		}

		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) || p.path == modulePath+"/internal/wtf8" {
				continue
			}
			if dirs == nil {
				dirs = newDirectiveIndex(p.fset)
			}
			pkgOwner := "ekuma.init"
			if p.path != modulePath {
				pkgOwner = strings.TrimPrefix(strings.TrimPrefix(p.path, modulePath+"/"), "internal/") + ".init"
			}
			for _, file := range p.files {
				dirs.addFile(file)
				for _, decl := range file.Decls {
					switch d := decl.(type) {
					case *ast.GenDecl:
						for _, spec := range d.Specs {
							vs, ok := spec.(*ast.ValueSpec)
							if !ok {
								continue
							}
							for _, val := range vs.Values {
								inspect(&p, file, d, val, pkgOwner)
							}
						}
					case *ast.FuncDecl:
						if d.Body == nil {
							continue
						}
						inspect(&p, file, d.Body, d.Body, shortOwner(&p, d))
					}
				}
			}
		}
		if dirs != nil {
			dirs.reportErrors(t, dirBoundedWTF8)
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
var builderStringToNewStringAllowlist = map[string]string{}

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
	if pkgPath == modulePath+"/internal/poll" && typeName == "StringBuilder" {
		return "(*poll.StringBuilder).String", true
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
// NewBuilderString, NewStdBuilderString, NewASCIIBuilderString, or NewConcatenatedBuilderString.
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
								t.Errorf("%v: %s calls %s directly; use NewBufferString, NewBuilderString, NewStdBuilderString, NewASCIIBuilderString, or allowlist",
									p.fset.Position(call.Pos()), owner, what)
							}
						}
						if target := newStringTargets[callee]; target != "" && len(call.Args) == 1 {
							if kind, ok := exprBuilderKind(call.Args[0]); ok {
								if builderStringToNewStringAllowlist[owner] != "" {
									usedBuilderToNew[owner] = true
								} else {
									t.Errorf("%v: %s passes %s to %s; use NewBuilderString, NewStdBuilderString, NewASCIIBuilderString, or NewConcatenatedBuilderString",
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

// checkedSlice reports whether a slice requires an audited allocation or variadic append.
func checkedSlice(path string, typ types.Type, valueObj types.Object) bool {
	sl, ok := typ.Underlying().(*types.Slice)
	if !ok {
		return false
	}
	elem := types.Unalias(sl.Elem())
	if named, ok := elem.(*types.Named); ok && named.Obj() == valueObj {
		return true
	}
	if path != storagePath && path != modulePath+"/internal/json" {
		return false
	}
	// A generic allocation can instantiate any of the audited element types.
	if _, ok := elem.(*types.TypeParam); ok {
		return true
	}
	basic, ok := elem.Underlying().(*types.Basic)
	return ok && (basic.Kind() == types.Int32 || basic.Kind() == types.Float64 || basic.Kind() == types.Uint8)
}

// hasUnboundedTypeParam reports whether the memory size of t depends on an
// uninstantiated type parameter.
func hasUnboundedTypeParam(t types.Type) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	if _, ok := t.(*types.TypeParam); ok {
		return true
	}
	switch u := t.Underlying().(type) {
	case *types.Array:
		return hasUnboundedTypeParam(u.Elem())
	case *types.Struct:
		for field := range u.Fields() {
			if hasUnboundedTypeParam(field.Type()) {
				return true
			}
		}
	}
	return false
}

// makeAllocLimit returns the maximum constant element or entry count allowed for a
// direct make call of type typ without polling, matching poll.AllocLimit.
func makeAllocLimit(sizes types.Sizes, typ types.Type, numArgs int) (int64, bool) {
	if typ == nil {
		return 0, false
	}
	switch u := typ.Underlying().(type) {
	case *types.Slice:
		if hasUnboundedTypeParam(u.Elem()) {
			return 0, true
		}
		return int64(poll.Interval) / max(int64(1), sizes.Sizeof(u.Elem())), true
	case *types.Map:
		if numArgs < 2 {
			return 0, false
		}
		entry := types.NewStruct([]*types.Var{
			types.NewField(0, nil, "key", u.Key(), false),
			types.NewField(0, nil, "value", u.Elem(), false),
		}, nil)
		if hasUnboundedTypeParam(entry) {
			return 0, true
		}
		return int64(poll.Interval) / max(int64(1), sizes.Sizeof(entry)), true
	default:
		return 0, false
	}
}

// TestDynamicValueSliceAndBulkBuiltinBoundary checks allocations, variadic appends,
// copies and clears that need a polled helper or an audited //ekuma:bounded-alloc / //ekuma:bounded-bulk directive.
func TestDynamicValueSliceAndBulkBuiltinBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		sizes := types.SizesFor("gc", prog.goarch)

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

		isFixedSmallArg := func(p *checkedPackage, expr ast.Expr, roTables map[*types.Var]int64, smallVars map[*types.Var]bool) bool {
			const maxSmall = int64(poll.Interval)
			expr = ast.Unparen(expr)
			if isBoundedSpanType(p.info.TypeOf(expr)) {
				return true
			}
			// Fixed-size array, read-only package table, or slice of fixed-size array (e.g. buf[:], a.buf[:n]).
			checkArr := func(e ast.Expr) bool {
				e = ast.Unparen(e)
				if isBoundedSpanType(p.info.TypeOf(e)) {
					return true
				}
				if id, ok := e.(*ast.Ident); ok {
					if v, ok := p.info.Uses[id].(*types.Var); ok {
						if smallVars[v] {
							return true
						}
						if n, ok := roTables[v]; ok && n <= maxSmall {
							return true
						}
					}
				}
				if n, ok := compositeLitLen(p, e); ok && n <= maxSmall {
					return true
				}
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
					if hiID, ok := ast.Unparen(se.High).(*ast.Ident); ok {
						if hiVar, ok := p.info.Uses[hiID].(*types.Var); ok && smallVars[hiVar] {
							return true
						}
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

		isBoundedAllocArg := func(p *checkedPackage, expr ast.Expr, limit int64, roTables map[*types.Var]int64, varBounds map[*types.Var]int64) bool {
			expr = ast.Unparen(expr)
			if v, ok := constInt(p, expr); ok && v <= limit {
				return true
			}
			if id, ok := expr.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok {
					if b, ok := varBounds[v]; ok && b <= limit {
						return true
					}
				}
			}
			call, ok := expr.(*ast.CallExpr)
			if !ok {
				return false
			}
			// poll.AllocLimit[T]() is by definition <= limit for same/smaller T.
			if sel, ok := ast.Unparen(call.Fun).(*ast.IndexExpr); ok {
				if s, ok := ast.Unparen(sel.X).(*ast.SelectorExpr); ok {
					if fn, ok := used(p.info.Uses[s.Sel]).(*types.Func); ok && fn.Pkg() != nil && fn.Pkg().Path() == modulePath+"/internal/poll" && fn.Name() == "AllocLimit" {
						return true
					}
				}
			}
			id, ok := ast.Unparen(call.Fun).(*ast.Ident)
			if !ok {
				return false
			}
			bi, ok := p.info.Uses[id].(*types.Builtin)
			if !ok {
				return false
			}
			if bi.Name() == "min" {
				for _, arg := range call.Args {
					if v, ok := constInt(p, arg); ok && v >= 0 && v <= limit {
						return true
					}
					if argID, ok := ast.Unparen(arg).(*ast.Ident); ok {
						if av, ok := p.info.Uses[argID].(*types.Var); ok {
							if b, ok := varBounds[av]; ok && b <= limit {
								return true
							}
						}
					}
				}
			}
			if bi.Name() == "len" && len(call.Args) == 1 {
				if isBoundedSpanType(p.info.TypeOf(call.Args[0])) && int64(poll.Interval) <= limit {
					return true
				}
				if argID, ok := ast.Unparen(call.Args[0]).(*ast.Ident); ok {
					if av, ok := p.info.Uses[argID].(*types.Var); ok {
						if n, ok := roTables[av]; ok && n <= limit {
							return true
						}
						if b, ok := varBounds[av]; ok && b <= limit {
							return true
						}
					}
				}
				t := p.info.TypeOf(call.Args[0])
				if t != nil {
					t = types.Unalias(t)
					if ptr, ok := t.(*types.Pointer); ok {
						t = types.Unalias(ptr.Elem())
					}
					if arr, ok := t.(*types.Array); ok && arr.Len() <= limit {
						return true
					}
				}
			}
			return false
		}

		var dirs *directiveIndex
		var allocCount, bulkCount int

		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !isLoopPollingTargetPkg(p.path) {
				continue
			}
			if dirs == nil {
				dirs = newDirectiveIndex(p.fset)
			}
			roTables := collectReadOnlyPkgTables(p)
			onceOnly := collectOnceOnlyFuncs(p)
			for _, file := range p.files {
				dirs.addFile(file)
				if p.isValidationFile(file) || strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
						continue
					}
					if fn.Name.Name == "init" {
						continue
					}
					if fobj, ok := p.info.Defs[fn.Name].(*types.Func); ok && onceOnly[fobj] {
						continue
					}
					owner := shortOwner(p, fn)
					var byteChunk token.Pos
					var wideBulk bool

					extractVarBounds := func(cond ast.Expr, positive bool, varBounds map[*types.Var]int64, smallVars map[*types.Var]bool) {
						var flatten func(e ast.Expr, op token.Token) []ast.Expr
						flatten = func(e ast.Expr, op token.Token) []ast.Expr {
							e = ast.Unparen(e)
							if bin, ok := e.(*ast.BinaryExpr); ok && bin.Op == op {
								return append(flatten(bin.X, op), flatten(bin.Y, op)...)
							}
							return []ast.Expr{e}
						}
						var parts []ast.Expr
						if positive {
							parts = flatten(cond, token.LAND)
						} else {
							parts = flatten(cond, token.LOR)
						}
						for _, part := range parts {
							bin, ok := ast.Unparen(part).(*ast.BinaryExpr)
							if !ok {
								continue
							}
							op := bin.Op
							if !positive {
								switch op {
								case token.LSS:
									op = token.GEQ
								case token.LEQ:
									op = token.GTR
								case token.GTR:
									op = token.LEQ
								case token.GEQ:
									op = token.LSS
								default:
									continue
								}
							}
							var target *types.Var
							var bound int64
							var hasBound bool
							extractTarget := func(e ast.Expr) *types.Var {
								e = ast.Unparen(e)
								if id, ok := e.(*ast.Ident); ok {
									v, _ := p.info.Uses[id].(*types.Var)
									return v
								}
								if call, ok := e.(*ast.CallExpr); ok && len(call.Args) == 1 {
									if cid, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
										if bi, ok := p.info.Uses[cid].(*types.Builtin); ok && (bi.Name() == "len" || bi.Name() == "cap") {
											if aid, ok := ast.Unparen(call.Args[0]).(*ast.Ident); ok {
												v, _ := p.info.Uses[aid].(*types.Var)
												return v
											}
										}
									}
								}
								return nil
							}
							switch op {
							case token.LSS, token.LEQ:
								target = extractTarget(bin.X)
								if v, ok := constInt(p, bin.Y); ok && v >= 0 {
									bound = v
									if op == token.LSS && bound > 0 {
										bound--
									}
									hasBound = true
								}
							case token.GTR, token.GEQ:
								target = extractTarget(bin.Y)
								if v, ok := constInt(p, bin.X); ok && v >= 0 {
									bound = v
									if op == token.GTR && bound > 0 {
										bound--
									}
									hasBound = true
								}
							}
							if target != nil && hasBound {
								if prev, exists := varBounds[target]; !exists || bound < prev {
									varBounds[target] = bound
								}
								if bound <= int64(poll.Interval) {
									smallVars[target] = true
								}
							}
						}
					}

					bodyExits := func(body *ast.BlockStmt) bool {
						if body == nil || len(body.List) == 0 {
							return false
						}
						switch last := body.List[len(body.List)-1].(type) {
						case *ast.ReturnStmt, *ast.BranchStmt:
							return true
						case *ast.ExprStmt:
							if call, ok := ast.Unparen(last.X).(*ast.CallExpr); ok {
								switch fun := ast.Unparen(call.Fun).(type) {
								case *ast.Ident:
									return fun.Name == "panic"
								case *ast.SelectorExpr:
									return strings.HasPrefix(fun.Sel.Name, "Throw")
								}
							}
						}
						return false
					}

					checkExpr := func(root ast.Node, varBounds map[*types.Var]int64, smallVars map[*types.Var]bool) {
						if root == nil {
							return
						}
						ast.Inspect(root, func(n ast.Node) bool {
							if call, ok := n.(*ast.CallExpr); ok && isSyncOnceCall(p, call) {
								return false
							}
							if id, ok := n.(*ast.Ident); ok && (id.Name == "PollChunk" || id.Name == "Chunk") {
								if c, ok := p.info.Uses[id].(*types.Const); ok && c.Pkg() != nil {
									switch c.Pkg().Path() {
									case storagePath, modulePath + "/internal/runtime/value", modulePath + "/internal/poll":
										byteChunk = id.Pos()
									}
								}
							}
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
							if bi.Name() == "append" && !call.Ellipsis.IsValid() {
								return true
							}
							// An audited operation must still use an element-aware bound.
							switch bi.Name() {
							case "make", "append", "copy", "clear":
								if sl, ok := p.info.TypeOf(call.Args[0]).Underlying().(*types.Slice); ok {
									b, ok := sl.Elem().Underlying().(*types.Basic)
									if !ok || b.Kind() != types.Uint8 && b.Kind() != types.Int8 {
										wideBulk = true
									}
								}
							}
							switch bi.Name() {
							case "make":
								typ := p.info.TypeOf(call)
								limit, check := makeAllocLimit(sizes, typ, len(call.Args))
								if !check {
									return true
								}
								if !slices.ContainsFunc(call.Args[1:], func(arg ast.Expr) bool {
									return !isBoundedAllocArg(p, arg, limit, roTables, varBounds)
								}) {
									return true
								}
								if dirs.consumeEnclosingStmt(file, dirBoundedAlloc, fn.Body, call) {
									return true
								}
								allocCount++
								t.Errorf("%v: %s calls make on %s without poll.MakeSlice/MakeSliceCap/MakeMap or //ekuma:bounded-alloc", p.fset.Position(call.Pos()), owner, typ)
							case "append":
								if !checkedSlice(p.path, p.info.TypeOf(call), storageValueObj) {
									return true
								}
								if dirs.consumeEnclosingStmt(file, dirBoundedAlloc, fn.Body, call) {
									return true
								}
								allocCount++
								t.Errorf("%v: %s calls %s on %s without checked allocation and copy helpers or //ekuma:bounded-alloc", p.fset.Position(call.Pos()), owner, bi.Name(), p.info.TypeOf(call))
							case "copy":
								if len(call.Args) == 2 && (isFixedSmallArg(p, call.Args[0], roTables, smallVars) || isFixedSmallArg(p, call.Args[1], roTables, smallVars)) {
									return true
								}
								if dirs.consumeEnclosingStmt(file, dirBoundedBulk, fn.Body, call) {
									return true
								}
								bulkCount++
								t.Errorf("%v: %s calls copy(...) without chunked helper or //ekuma:bounded-bulk", p.fset.Position(call.Pos()), owner)
							case "clear":
								if len(call.Args) == 1 && isFixedSmallArg(p, call.Args[0], roTables, smallVars) {
									return true
								}
								if dirs.consumeEnclosingStmt(file, dirBoundedBulk, fn.Body, call) {
									return true
								}
								bulkCount++
								t.Errorf("%v: %s calls clear(...) without chunked helper or //ekuma:bounded-bulk", p.fset.Position(call.Pos()), owner)
							}
							return true
						})
					}

					var walkBlock func(stmts []ast.Stmt, parentBounds map[*types.Var]int64, parentSmall map[*types.Var]bool)
					walkBlock = func(stmts []ast.Stmt, parentBounds map[*types.Var]int64, parentSmall map[*types.Var]bool) {
						varBounds := maps.Clone(parentBounds)
						if varBounds == nil {
							varBounds = map[*types.Var]int64{}
						}
						smallVars := maps.Clone(parentSmall)
						if smallVars == nil {
							smallVars = map[*types.Var]bool{}
						}
						for _, stmt := range stmts {
							switch s := stmt.(type) {
							case *ast.IfStmt:
								if s.Init != nil {
									checkExpr(s.Init, varBounds, smallVars)
								}
								checkExpr(s.Cond, varBounds, smallVars)
								thenBounds := maps.Clone(varBounds)
								thenSmall := maps.Clone(smallVars)
								extractVarBounds(s.Cond, true, thenBounds, thenSmall)
								walkBlock(s.Body.List, thenBounds, thenSmall)
								if s.Else != nil {
									elseBounds := maps.Clone(varBounds)
									elseSmall := maps.Clone(smallVars)
									extractVarBounds(s.Cond, false, elseBounds, elseSmall)
									if blk, ok := s.Else.(*ast.BlockStmt); ok {
										walkBlock(blk.List, elseBounds, elseSmall)
									} else {
										walkBlock([]ast.Stmt{s.Else}, elseBounds, elseSmall)
									}
								}
								if bodyExits(s.Body) {
									extractVarBounds(s.Cond, false, varBounds, smallVars)
								}
							case *ast.BlockStmt:
								walkBlock(s.List, varBounds, smallVars)
							case *ast.ForStmt:
								if s.Init != nil {
									checkExpr(s.Init, varBounds, smallVars)
								}
								checkExpr(s.Cond, varBounds, smallVars)
								checkExpr(s.Post, varBounds, smallVars)
								walkBlock(s.Body.List, varBounds, smallVars)
							case *ast.RangeStmt:
								checkExpr(s.X, varBounds, smallVars)
								walkBlock(s.Body.List, varBounds, smallVars)
							case *ast.SwitchStmt:
								if s.Init != nil {
									checkExpr(s.Init, varBounds, smallVars)
								}
								checkExpr(s.Tag, varBounds, smallVars)
								walkBlock(s.Body.List, varBounds, smallVars)
							case *ast.TypeSwitchStmt:
								if s.Init != nil {
									checkExpr(s.Init, varBounds, smallVars)
								}
								checkExpr(s.Assign, varBounds, smallVars)
								walkBlock(s.Body.List, varBounds, smallVars)
							case *ast.CaseClause:
								for _, e := range s.List {
									checkExpr(e, varBounds, smallVars)
								}
								walkBlock(s.Body, varBounds, smallVars)
							case *ast.SelectStmt:
								walkBlock(s.Body.List, varBounds, smallVars)
							case *ast.CommClause:
								checkExpr(s.Comm, varBounds, smallVars)
								walkBlock(s.Body, varBounds, smallVars)
							case *ast.LabeledStmt:
								walkBlock([]ast.Stmt{s.Stmt}, varBounds, smallVars)
							default:
								checkExpr(stmt, varBounds, smallVars)
							}
						}
					}
					walkBlock(fn.Body.List, nil, nil)
					if wideBulk && byteChunk.IsValid() {
						t.Errorf("%v: %s uses a byte chunk with non-byte slice operations; use poll.Interval or poll.ChunkFor", p.fset.Position(byteChunk), owner)
					}
				}
			}
		}
		if allocCount > 0 || bulkCount > 0 {
			t.Logf("flagged dynamic slice allocations: %d, bulk copy/clear: %d", allocCount, bulkCount)
		}
		if dirs != nil {
			dirs.reportErrors(t, dirBoundedAlloc, dirBoundedBulk)
		}
	})
}

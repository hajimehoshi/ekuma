// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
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
	"runtime/engine.ExecutionContext.ConcatStrings":          "pre-charged with poll.BeforeAllocBytes and handed directly to RealmNewConcatenatedBuilderString",
	"runtime/engine.ExecutionContext.concatASCIIBytesString": "pre-charged with poll.BeforeAllocBytes and handed directly to RealmNewConcatenatedBuilderString",
	"runtime/engine.ExecutionContext.concatStringASCIIBytes": "pre-charged with poll.BeforeAllocBytes and handed directly to RealmNewConcatenatedBuilderString",
	"runtime/quiet.replaceOnce":                              "bounded to maxRegExpKernelBytes (64 KiB) and handed directly to newStdBuilderString",
	"wtf8.Builder.sb":                                        "backing builder wrapped by LimitedBuilder with explicit chargeGrowth",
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

// TestChargedStringBuilders checks that functions and types across JS-input-facing packages
// do not instantiate raw strings.Builder outside an explicit allowlist, ensuring string
// construction uses poll.StringBuilder so capacity-doubling growth is charged to the active poller.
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
			if !isBulkStdlibTargetPkg(p.path) && !isLoopPollingTargetPkg(p.path) {
				continue
			}
			pkgRel := strings.TrimPrefix(p.path, modulePath+"/internal/")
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
		checkBoundedStringKeyMapOps(t, prog, dirs, chunkAcc, false)
		checkBoundedStringComparisons(t, prog, dirs, chunkAcc, false)
		checkBoundedFmtStringArgs(t, prog, dirs, false)
		dirs.reportErrors(t, dirBoundedStdlib)
	})
}

// TestBoundedStringKeyMapOps checks that JS-input-facing packages do not perform unpolled
// map[string] / map[wtf8.String] lookups, writes, or deletes on unbounded string keys.
func TestBoundedStringKeyMapOps(t *testing.T) {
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
		checkBoundedStringKeyMapOps(t, prog, dirs, chunkAcc, true)
	})
}

// TestBoundedStringComparisons checks that JS-input-facing packages do not perform unpolled
// dynamic string equality comparisons (a == b / a != b) on unbounded strings.
func TestBoundedStringComparisons(t *testing.T) {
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
		checkBoundedStringComparisons(t, prog, dirs, chunkAcc, true)
	})
}

func underlyingMap(t types.Type) (*types.Map, bool) {
	if t == nil {
		return nil, false
	}
	mt, ok := t.Underlying().(*types.Map)
	return mt, ok
}

func isStringUnderlying(t types.Type) bool {
	if t == nil {
		return false
	}
	if b, ok := t.Underlying().(*types.Basic); ok {
		return b.Kind() == types.String
	}
	if tp, ok := types.Unalias(t).(*types.TypeParam); ok {
		if iface, ok := tp.Constraint().Underlying().(*types.Interface); ok {
			for etyp := range iface.EmbeddedTypes() {
				if u, ok := etyp.(*types.Union); ok {
					for term := range u.Terms() {
						if isStringUnderlying(term.Type()) {
							return true
						}
					}
				} else if isStringUnderlying(etyp) {
					return true
				}
			}
		}
	}
	return false
}

type bulkCheckKind uint8

const (
	bulkCheckStdlib bulkCheckKind = 1 << iota
	bulkCheckStringMap
	bulkCheckStringCmp
)

func checkBoundedBulkStdlibCalls(t *testing.T, prog *program, dirs *directiveIndex, chunkAcc *chunkAccountingChecker, report bool) {
	t.Helper()
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isBulkStdlibTargetPkg(p.path) {
			continue
		}
		errs := checkBoundedBulkStdlibCallsPkg(p, dirs, chunkAcc)
		if report {
			for _, msg := range errs {
				t.Error(msg)
			}
		}
	}
}

func checkBoundedStringKeyMapOps(t *testing.T, prog *program, dirs *directiveIndex, chunkAcc *chunkAccountingChecker, report bool) {
	t.Helper()
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isBulkStdlibTargetPkg(p.path) {
			continue
		}
		errs := checkBoundedOpsPkg(p, dirs, chunkAcc, bulkCheckStringMap)
		if report {
			for _, msg := range errs {
				t.Error(msg)
			}
		}
	}
}

func checkBoundedStringComparisons(t *testing.T, prog *program, dirs *directiveIndex, chunkAcc *chunkAccountingChecker, report bool) {
	t.Helper()
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isBulkStdlibTargetPkg(p.path) {
			continue
		}
		errs := checkBoundedOpsPkg(p, dirs, chunkAcc, bulkCheckStringCmp)
		if report {
			for _, msg := range errs {
				t.Error(msg)
			}
		}
	}
}

func checkBoundedBulkStdlibCallsPkg(p *checkedPackage, dirs *directiveIndex, chunkAcc *chunkAccountingChecker) []string {
	return checkBoundedOpsPkg(p, dirs, chunkAcc, bulkCheckStdlib)
}

func checkBoundedOpsPkg(p *checkedPackage, dirs *directiveIndex, chunkAcc *chunkAccountingChecker, kind bulkCheckKind) []string {
	var errs []string
	flaggedFuncs := map[string]map[string]bool{
		"strings": {
			"Compare":   true,
			"IndexByte": true, "Index": true, "IndexAny": true, "IndexFunc": true, "IndexRune": true,
			"LastIndex": true, "LastIndexByte": true, "LastIndexAny": true, "LastIndexFunc": true,
			"Contains": true, "ContainsAny": true, "ContainsRune": true, "Count": true,
			"Cut": true, "CutPrefix": true, "CutSuffix": true,
			"HasPrefix": true, "HasSuffix": true, "EqualFold": true,
			"ToLower": true, "ToUpper": true, "ToValidUTF8": true,
			"Repeat": true, "Replace": true, "ReplaceAll": true,
			"Split": true, "SplitN": true, "SplitAfter": true, "SplitAfterN": true,
			"SplitSeq": true, "SplitAfterSeq": true, "Lines": true,
			"Fields": true, "FieldsFunc": true, "FieldsSeq": true, "FieldsFuncSeq": true,
			"Join": true, "Clone": true, "Map": true,
			"Trim": true, "TrimSpace": true, "TrimLeft": true, "TrimRight": true,
			"TrimFunc": true, "TrimLeftFunc": true, "TrimRightFunc": true,
			"TrimPrefix": true, "TrimSuffix": true,
		},
		"bytes": {
			"IndexByte": true, "Index": true, "IndexAny": true, "IndexFunc": true, "IndexRune": true,
			"LastIndex": true, "LastIndexByte": true, "LastIndexAny": true, "LastIndexFunc": true,
			"Contains": true, "ContainsAny": true, "ContainsRune": true, "Count": true,
			"Cut": true, "CutPrefix": true, "CutSuffix": true,
			"HasPrefix": true, "HasSuffix": true, "EqualFold": true,
			"Repeat": true, "Replace": true, "ReplaceAll": true,
			"Split": true, "SplitN": true, "SplitAfter": true, "SplitAfterN": true,
			"SplitSeq": true, "SplitAfterSeq": true, "Lines": true,
			"Join": true, "Fields": true, "FieldsFunc": true, "FieldsSeq": true, "FieldsFuncSeq": true,
			"ToLower": true, "ToUpper": true, "Equal": true, "Compare": true, "Clone": true,
			"Trim": true, "TrimSpace": true, "TrimLeft": true, "TrimRight": true,
			"TrimFunc": true, "TrimLeftFunc": true, "TrimRightFunc": true,
			"TrimPrefix": true, "TrimSuffix": true,
		},
		"unicode/utf8": {
			"RuneCount": true, "RuneCountInString": true, "Valid": true, "ValidString": true,
		},
		"slices": {
			"Clone": true, "Grow": true, "Reverse": true, "Sort": true, "SortFunc": true, "SortStableFunc": true,
			"Equal": true, "EqualFunc": true, "Compare": true, "CompareFunc": true,
			"Contains": true, "ContainsFunc": true, "Index": true, "IndexFunc": true,
			"Delete": true, "DeleteFunc": true, "Compact": true, "CompactFunc": true,
			"Concat": true, "Insert": true, "Replace": true, "Repeat": true,
			"IsSorted": true, "IsSortedFunc": true, "Min": true, "Max": true, "Sorted": true, "Collect": true,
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
			"Cmp": true, "CmpAbs": true, "SetBits": true, "TrailingZeroBits": true,
		},
	}

	roTables := collectReadOnlyPkgTables(p)
	onceOnly := collectOnceOnlyFuncs(p)
	constParams := collectConstStringParams(p)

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
				if constParams[v] {
					return true
				}
				if n, ok := roTables[v]; ok && n <= limit {
					return true
				}
			}
		}
		if call, ok := expr.(*ast.CallExpr); ok {
			if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
				if fobj, ok := used(p.info.Uses[sel.Sel]).(*types.Func); ok && fobj.Pkg() != nil && fobj.Pkg().Path() == "strconv" {
					switch fobj.Name() {
					case "Itoa", "FormatInt", "FormatUint", "FormatFloat", "FormatBool", "QuoteRune":
						return true
					}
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
					if call, ok := n.(*ast.CallExpr); ok {
						if isSyncOnceCall(p, call) {
							return false
						}
					}
					if kind&bulkCheckStringMap != 0 {
						switch node := n.(type) {
						case *ast.IndexExpr:
							if mt, ok := underlyingMap(p.info.TypeOf(node.X)); ok && isStringUnderlying(mt.Key()) {
								if isChunkArg(node.Index, int64(poll.Interval), blockVars, rangePairs, chunkVars) {
									return true
								}
								if dirs.consumeEnclosingStmt(file, dirBoundedStdlib, fn.Body, node) {
									return true
								}
								if dirs.consumeEnclosingStmt(file, dirBoundedChunk, fn.Body, node) {
									if chunkAcc != nil && !chunkAcc.isAccounted(fnObj) {
										errs = append(errs, fmt.Sprintf("%v: %s uses //ekuma:bounded-chunk on string-keyed map access without polling or cumulative work charging", p.fset.Position(node.Pos()), owner))
									}
									return true
								}
								errs = append(errs, fmt.Sprintf("%v: %s accesses string-keyed map %s with unbounded key; use poll.StringMap or guard len(key) <= poll.Interval", p.fset.Position(node.Pos()), owner, mt))
							}
						case *ast.CallExpr:
							if len(node.Args) == 2 {
								if id, ok := ast.Unparen(node.Fun).(*ast.Ident); ok {
									if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "delete" {
										if mt, ok := underlyingMap(p.info.TypeOf(node.Args[0])); ok && isStringUnderlying(mt.Key()) {
											if isChunkArg(node.Args[1], int64(poll.Interval), blockVars, rangePairs, chunkVars) {
												return true
											}
											if dirs.consumeEnclosingStmt(file, dirBoundedStdlib, fn.Body, node) {
												return true
											}
											if dirs.consumeEnclosingStmt(file, dirBoundedChunk, fn.Body, node) {
												if chunkAcc != nil && !chunkAcc.isAccounted(fnObj) {
													errs = append(errs, fmt.Sprintf("%v: %s uses //ekuma:bounded-chunk on string-keyed map delete without polling or cumulative work charging", p.fset.Position(node.Pos()), owner))
												}
												return true
											}
											errs = append(errs, fmt.Sprintf("%v: %s deletes from string-keyed map %s with unbounded key; use poll.StringMap or guard len(key) <= poll.Interval", p.fset.Position(node.Pos()), owner, mt))
										}
									}
								}
							}
						}
					}
					if kind&bulkCheckStringCmp != 0 {
						if bin, ok := n.(*ast.BinaryExpr); ok && (bin.Op == token.EQL || bin.Op == token.NEQ) {
							if isStringUnderlying(p.info.TypeOf(bin.X)) && isStringUnderlying(p.info.TypeOf(bin.Y)) {
								if !isChunkArg(bin.X, int64(poll.Chunk), blockVars, rangePairs, chunkVars) &&
									!isChunkArg(bin.Y, int64(poll.Chunk), blockVars, rangePairs, chunkVars) {
									if dirs.consumeEnclosingStmt(file, dirBoundedStdlib, fn.Body, bin) {
										return true
									}
									if dirs.consumeEnclosingStmt(file, dirBoundedChunk, fn.Body, bin) {
										if chunkAcc != nil && !chunkAcc.isAccounted(fnObj) {
											errs = append(errs, fmt.Sprintf("%v: %s uses //ekuma:bounded-chunk on string comparison without polling or cumulative work charging", p.fset.Position(bin.Pos()), owner))
										}
										return true
									}
									errs = append(errs, fmt.Sprintf("%v: %s compares unbounded strings with %s; use poll.EqualString or guard length", p.fset.Position(bin.Pos()), owner, bin.Op))
								}
							}
						}
					}
					if kind&bulkCheckStdlib == 0 {
						return true
					}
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
					} else if pkgPath == "cmp" && fobj.Name() == "Compare" {
						var argType types.Type
						if inst, ok := p.info.Instances[id]; ok && inst.TypeArgs != nil && inst.TypeArgs.Len() == 1 {
							argType = inst.TypeArgs.At(0)
						} else if len(call.Args) >= 1 {
							argType = p.info.TypeOf(call.Args[0])
						}
						if isStringUnderlying(argType) {
							matched = "cmp.Compare"
						}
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
					case "slices.Contains", "slices.ContainsFunc", "slices.Index", "slices.IndexFunc",
						"slices.Clone", "slices.Reverse", "slices.Sort", "slices.SortFunc", "slices.SortStableFunc",
						"slices.Delete", "slices.DeleteFunc", "slices.Compact", "slices.CompactFunc",
						"slices.IsSorted", "slices.IsSortedFunc", "slices.Min", "slices.Max", "slices.Sorted":
						if len(call.Args) >= 1 && isChunkArg(call.Args[0], maxGrow, blockVars, rangePairs, chunkVars) {
							return true
						}
					case "slices.Equal", "slices.EqualFunc", "slices.Compare", "slices.CompareFunc":
						if len(call.Args) >= 2 && (isChunkArg(call.Args[0], maxGrow, blockVars, rangePairs, chunkVars) || isChunkArg(call.Args[1], maxGrow, blockVars, rangePairs, chunkVars)) {
							return true
						}
					case "strings.IndexByte", "strings.Index", "strings.IndexAny", "strings.IndexFunc", "strings.IndexRune",
						"strings.LastIndex", "strings.LastIndexByte", "strings.LastIndexAny", "strings.LastIndexFunc",
						"strings.Contains", "strings.ContainsAny", "strings.ContainsRune", "strings.Count",
						"strings.Cut", "strings.Replace", "strings.Fields", "strings.FieldsFunc",
						"strings.SplitN", "strings.SplitAfter", "strings.SplitAfterN",
						"strings.ToLower", "strings.ToUpper", "strings.ToValidUTF8", "strings.Clone",
						"strings.Trim", "strings.TrimSpace", "strings.TrimLeft", "strings.TrimRight",
						"strings.TrimFunc", "strings.TrimLeftFunc", "strings.TrimRightFunc",
						"bytes.IndexByte", "bytes.Index", "bytes.IndexAny", "bytes.IndexFunc", "bytes.IndexRune",
						"bytes.LastIndex", "bytes.LastIndexByte", "bytes.LastIndexAny", "bytes.LastIndexFunc",
						"bytes.Contains", "bytes.ContainsAny", "bytes.ContainsRune", "bytes.Count",
						"bytes.Cut", "bytes.Replace", "bytes.Fields", "bytes.FieldsFunc", "bytes.SplitN",
						"bytes.ToLower", "bytes.ToUpper", "bytes.Clone",
						"bytes.Trim", "bytes.TrimSpace", "bytes.TrimLeft", "bytes.TrimRight",
						"bytes.TrimFunc", "bytes.TrimLeftFunc", "bytes.TrimRightFunc",
						"unicode/utf8.RuneCount", "unicode/utf8.RuneCountInString", "unicode/utf8.Valid", "unicode/utf8.ValidString":
						if len(call.Args) >= 1 && isChunkArg(call.Args[0], maxChunk, blockVars, rangePairs, chunkVars) {
							return true
						}
					case "bytes.Equal", "bytes.Compare", "bytes.EqualFold",
						"bytes.HasPrefix", "bytes.HasSuffix", "bytes.CutPrefix", "bytes.CutSuffix", "bytes.TrimPrefix", "bytes.TrimSuffix",
						"strings.Compare", "strings.EqualFold",
						"strings.HasPrefix", "strings.HasSuffix", "strings.CutPrefix", "strings.CutSuffix", "strings.TrimPrefix", "strings.TrimSuffix",
						"cmp.Compare":
						if len(call.Args) >= 2 && (isChunkArg(call.Args[0], maxChunk, blockVars, rangePairs, chunkVars) || isChunkArg(call.Args[1], maxChunk, blockVars, rangePairs, chunkVars)) {
							return true
						}
					}
					if dirs.consumeEnclosingStmt(file, dirBoundedStdlib, fn.Body, call) {
						return true
					}
					if dirs.consumeEnclosingStmt(file, dirBoundedChunk, fn.Body, call) {
						if chunkAcc != nil && !chunkAcc.isAccounted(fnObj) {
							errs = append(errs, fmt.Sprintf("%v: %s uses //ekuma:bounded-chunk on %s without polling or cumulative work charging", p.fset.Position(call.Pos()), owner, matched))
						}
						return true
					}
					errs = append(errs, fmt.Sprintf("%v: %s calls bulk stdlib %s without //ekuma:bounded-stdlib", p.fset.Position(call.Pos()), owner, matched))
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
						for _, lhs := range s.Lhs {
							checkExpr(lhs, blockVars, rangePairs, chunkVars)
						}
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
	return errs
}

// pollPackageMakeAllowlist lists non-test functions in internal/poll that intentionally
// call raw make([]T, ...) or make(map[K]V, n) as accounted allocation primitives.
var pollPackageMakeAllowlist = map[string]string{
	"poll.MakeSlice":     "accounted slice allocation primitive (charges BeforeAllocFor before make)",
	"poll.MakeSliceCap":  "accounted slice allocation primitive (charges BeforeAllocFor before make)",
	"poll.MakeMap":       "accounted map allocation primitive (charges BeforeAllocFor before make)",
	"poll.ShrinkMapMode": "unpolled Noop-mode branch only (!Enabled[P]())",
}

func checkPollPackageMakeBoundaryPkg(p *checkedPackage, allowlist map[string]string, usedAllow map[string]bool) []string {
	var errs []string
	for _, file := range p.files {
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
				if !ok || bi.Name() != "make" {
					return true
				}
				typ := p.info.TypeOf(call)
				if typ == nil {
					return true
				}
				switch typ.Underlying().(type) {
				case *types.Slice:
					// All make([]T, ...) calls in internal/poll must go through the allowlist.
				case *types.Map:
					if len(call.Args) < 2 {
						return true
					}
				default:
					return true
				}
				if allowlist[owner] != "" {
					usedAllow[owner] = true
					return true
				}
				errs = append(errs, fmt.Sprintf("%v: %s calls raw make on %s inside internal/poll; use MakeSlice/MakeSliceCap/MakeMap",
					p.fset.Position(call.Pos()), owner, typ))
				return true
			})
		}
	}
	return errs
}

// TestPollPackageMakeBoundary enforces that non-test code in internal/poll does not call
// raw make([]T, ...) or sized make(map[K]V, n) outside pollPackageMakeAllowlist.
func TestPollPackageMakeBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var pollPkg *checkedPackage
		for i := range prog.pkgs {
			if prog.pkgs[i].path == modulePath+"/internal/poll" {
				pollPkg = &prog.pkgs[i]
				break
			}
		}
		if pollPkg == nil {
			t.Fatal("internal/poll package not found")
		}
		usedAllow := map[string]bool{}
		for _, msg := range checkPollPackageMakeBoundaryPkg(pollPkg, pollPackageMakeAllowlist, usedAllow) {
			t.Error(msg)
		}
		for _, name := range slices.Sorted(maps.Keys(pollPackageMakeAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no pollPackageMakeAllowlist entry", name)
			}
		}
	})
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
	"runtime/engine.ExecutionContext.NewOwnedString":      "checked wrapper: checks limits.StringLength() and delegates to RealmPart.NewOwnedString",
	"runtime/engine.ExecutionContext.StringFromCodeUnits": "shortstrings.Builder.String allocates an exact-sized copy",
	"runtime/engine.ExecutionContext.CodePointsToString":  "shortstrings.Builder.String allocates an exact-sized copy",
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
			lookupMethod("internal/runtime/engine", "ExecutionContext", "NewOwnedString", true):      "ExecutionContext.NewOwnedString",
		}

		newStringTargets := map[types.Object]string{
			lookupMethod("internal/runtime/internal/heap", "RealmPart", "NewString", true):           "RealmPart.NewString",
			lookupFunc("internal/runtime/internal/heap", "RealmNewASCIIString"):                      "RealmNewASCIIString",
			lookupMethod("internal/runtime/internal/heap", "RealmPart", "NewOwnedString", true):      "RealmPart.NewOwnedString",
			lookupMethod("internal/runtime/internal/heap", "RealmPart", "newOwnedASCIIString", true): "RealmPart.newOwnedASCIIString",
			lookupMethod("internal/runtime/engine", "ExecutionContext", "NewString", true):           "ExecutionContext.NewString",
			lookupMethod("internal/runtime/engine", "ExecutionContext", "NewOwnedString", true):      "ExecutionContext.NewOwnedString",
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

// isWidenedAppendTargetPkg reports whether path is subject to the widened variadic-append
// and unbounded-loop single-element append checks.
func isWidenedAppendTargetPkg(path string) bool {
	if !isLoopPollingTargetPkg(path) {
		return false
	}
	switch path {
	case modulePath, modulePath + "/internal/compiler", modulePath + "/internal/bytecode":
		return false
	}
	return true
}

// checkedSlice reports whether a slice requires an audited variadic append in packages
// outside isWidenedAppendTargetPkg.
func checkedSlice(path string, typ types.Type, valueObj types.Object) bool {
	sl, ok := typ.Underlying().(*types.Slice)
	if !ok {
		return false
	}
	elem := types.Unalias(sl.Elem())
	if named, ok := elem.(*types.Named); ok && named.Obj() == valueObj {
		return true
	}
	return false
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

		// Collect polling primitives so unbounded (polled) loops can be identified.
		pollFuncs := map[types.Object]bool{}
		for _, name := range []string{
			"agent.Poll",
			"Poller.Poll",
			"agent.PollAt",
			"agent.PollStep",
			"PollerPollAtIndex",
			"ExecutionContext.proxyEnter",
		} {
			for _, obj := range prog.function(t, name) {
				pollFuncs[used(obj)] = true
			}
		}
		for _, fn := range pollPacerMethods(t, prog) {
			pollFuncs[used(fn)] = true
		}
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if p.path == modulePath+"/internal/poll" {
				for _, name := range []string{"Step", "Steps", "Ranges", "Copy", "CopyString", "Clear", "BeforeAllocFor", "BeforeAllocBytes", "Work"} {
					if obj := p.pkg.Scope().Lookup(name); obj != nil {
						pollFuncs[used(obj)] = true
					}
				}
				if iface, ok := p.pkg.Scope().Lookup("Poller").(*types.TypeName); ok {
					if it, ok := iface.Type().Underlying().(*types.Interface); ok {
						for m := range it.Methods() {
							pollFuncs[used(m)] = true
						}
					}
				}
				if iface, ok := p.pkg.Scope().Lookup("Mode").(*types.TypeName); ok {
					if it, ok := iface.Type().Underlying().(*types.Interface); ok {
						for m := range it.Methods() {
							pollFuncs[used(m)] = true
						}
					}
				}
			}
			if p.path == modulePath+"/internal/wtf8" {
				if obj := p.pkg.Scope().Lookup("Chunks"); obj != nil {
					pollFuncs[used(obj)] = true
				}
			}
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
					if fobj, ok := p.info.Defs[fn.Name].(*types.Func); ok {
						if packageLocalPollStepNames[shortOwner(p, fn)] {
							pollFuncs[used(fobj)] = true
						}
					}
				}
			}
		}

		isPollCall := func(p *checkedPackage, call *ast.CallExpr) bool {
			var id *ast.Ident
			switch fun := ast.Unparen(call.Fun).(type) {
			case *ast.Ident:
				id = fun
			case *ast.SelectorExpr:
				id = fun.Sel
			case *ast.IndexExpr:
				switch x := ast.Unparen(fun.X).(type) {
				case *ast.Ident:
					id = x
				case *ast.SelectorExpr:
					id = x.Sel
				}
			case *ast.IndexListExpr:
				switch x := ast.Unparen(fun.X).(type) {
				case *ast.Ident:
					id = x
				case *ast.SelectorExpr:
					id = x.Sel
				}
			}
			if id == nil {
				return false
			}
			obj := used(p.info.Uses[id])
			if pollFuncs[obj] {
				return true
			}
			if v, ok := obj.(*types.Var); ok && v.Name() == "poll" {
				if sig, ok := v.Type().Underlying().(*types.Signature); ok && sig.Params().Len() == 0 && sig.Results().Len() == 0 {
					return true
				}
			}
			return false
		}

		// Collect allocation-charging helpers that account for heap allocations in unbounded loops.
		allocChargeFuncs := map[types.Object]bool{}
		for _, name := range []string{
			"agent.ChargeAlloc",
			"Poller.ChargeAlloc",
			"PollerChargeAlloc",
			"Context.ChargeAlloc",
			"WatchdogPoller.ChargeAlloc",
		} {
			for _, obj := range prog.function(t, name) {
				allocChargeFuncs[used(obj)] = true
			}
		}
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if p.path == modulePath+"/internal/poll" {
				for _, name := range []string{"BeforeAllocFor", "BeforeAllocBytes"} {
					if obj := p.pkg.Scope().Lookup(name); obj != nil {
						allocChargeFuncs[used(obj)] = true
					}
				}
				if iface, ok := p.pkg.Scope().Lookup("AllocCharger").(*types.TypeName); ok {
					if it, ok := iface.Type().Underlying().(*types.Interface); ok {
						for m := range it.Methods() {
							allocChargeFuncs[used(m)] = true
						}
					}
				}
				break
			}
		}

		isAllocChargeCall := func(p *checkedPackage, call *ast.CallExpr) bool {
			var id *ast.Ident
			switch fun := ast.Unparen(call.Fun).(type) {
			case *ast.Ident:
				id = fun
			case *ast.SelectorExpr:
				id = fun.Sel
			case *ast.IndexExpr:
				switch x := ast.Unparen(fun.X).(type) {
				case *ast.Ident:
					id = x
				case *ast.SelectorExpr:
					id = x.Sel
				}
			case *ast.IndexListExpr:
				switch x := ast.Unparen(fun.X).(type) {
				case *ast.Ident:
					id = x
				case *ast.SelectorExpr:
					id = x.Sel
				}
			}
			if id == nil {
				return false
			}
			return allocChargeFuncs[used(p.info.Uses[id])]
		}

		stmtChargesAlloc := func(p *checkedPackage, stmt ast.Stmt) bool {
			if stmt == nil {
				return false
			}
			found := false
			ast.Inspect(stmt, func(n ast.Node) bool {
				if found {
					return false
				}
				if n != stmt {
					switch n.(type) {
					case *ast.FuncLit, *ast.IfStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt, *ast.ForStmt, *ast.RangeStmt:
						return false
					}
				}
				if call, ok := n.(*ast.CallExpr); ok && isAllocChargeCall(p, call) {
					found = true
					return false
				}
				return true
			})
			return found
		}

		isCapturingFuncLit := func(p *checkedPackage, lit *ast.FuncLit) bool {
			if lit == nil || lit.Body == nil {
				return false
			}
			localDefs := map[*types.Var]bool{}
			collectFields := func(fl *ast.FieldList) {
				if fl == nil {
					return
				}
				for _, f := range fl.List {
					for _, name := range f.Names {
						if v, ok := p.info.Defs[name].(*types.Var); ok {
							localDefs[v] = true
						}
					}
				}
			}
			if lit.Type != nil {
				collectFields(lit.Type.Params)
				collectFields(lit.Type.Results)
			}
			ast.Inspect(lit.Body, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					if v, ok := p.info.Defs[id].(*types.Var); ok {
						localDefs[v] = true
					}
				}
				return true
			})
			captures := false
			ast.Inspect(lit.Body, func(n ast.Node) bool {
				if captures {
					return false
				}
				if id, ok := n.(*ast.Ident); ok {
					if v, ok := p.info.Uses[id].(*types.Var); ok {
						if localDefs[v] || v.IsField() {
							return true
						}
						if v.Pkg() != nil && v.Parent() == v.Pkg().Scope() {
							return true
						}
						captures = true
						return false
					}
				}
				return true
			})
			return captures
		}

		isNonEscapingClosureCall := func(p *checkedPackage, call *ast.CallExpr) bool {
			if _, isLit := ast.Unparen(call.Fun).(*ast.FuncLit); isLit {
				return true
			}
			var id *ast.Ident
			switch fun := ast.Unparen(call.Fun).(type) {
			case *ast.Ident:
				id = fun
			case *ast.SelectorExpr:
				id = fun.Sel
			}
			if id == nil {
				return false
			}
			fobj, ok := used(p.info.Uses[id]).(*types.Func)
			if !ok || fobj.Pkg() == nil {
				return false
			}
			pkgPath := fobj.Pkg().Path()
			name := fobj.Name()
			switch pkgPath {
			case "sort":
				return name == "Search"
			case modulePath + "/internal/wtf8":
				return name == "MapWellFormed"
			case enginePath:
				switch name {
				case "protect", "Completion", "IfAbruptCloseIterator", "IfAbruptCloseIterators",
					"Run", "enter", "runIfAttached", "underFrame", "transitionOwn":
					return true
				}
			case modulePath + "/internal/builtin":
				return name == "lockedRun" || name == "mergeSort"
			}
			return false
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

		loopPolls := func(p *checkedPackage, loop ast.Node) bool {
			if rs, ok := loop.(*ast.RangeStmt); ok {
				if n, ok := constInt(p, rs.X); ok && n >= 0 && n <= int64(poll.Interval) {
					return false
				}
			}
			var roots []ast.Node
			switch l := loop.(type) {
			case *ast.ForStmt:
				roots = []ast.Node{l.Cond, l.Post, l.Body}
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
						case *ast.FuncLit, *ast.ForStmt, *ast.RangeStmt:
							return false
						}
					}
					if call, ok := n.(*ast.CallExpr); ok && isPollCall(p, call) {
						polled = true
						return false
					}
					return true
				})
			}
			return polled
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

					// Identify a slice target (either a local var or a struct field x.field) so
					// pre-sized allocations and capacity guards work for both locals and struct fields.
					type sliceTarget struct {
						base  *types.Var
						field *types.Var
					}
					targetOf := func(expr ast.Expr) (sliceTarget, bool) {
						expr = ast.Unparen(expr)
						switch e := expr.(type) {
						case *ast.Ident:
							if v, ok := p.info.Uses[e].(*types.Var); ok {
								return sliceTarget{base: v}, true
							}
							if v, ok := p.info.Defs[e].(*types.Var); ok {
								return sliceTarget{base: v}, true
							}
						case *ast.SelectorExpr:
							if f, ok := p.info.Uses[e.Sel].(*types.Var); ok {
								if xid, ok := ast.Unparen(e.X).(*ast.Ident); ok {
									if base, ok := p.info.Uses[xid].(*types.Var); ok {
										return sliceTarget{base: base, field: f}, true
									}
								}
							}
						}
						return sliceTarget{}, false
					}

					// Track slice targets pre-allocated with MakeSliceCap/MakeSlice/make or fixed arrays,
					// and slice targets that have a len(s) == cap(s) / cap(s)-len(s) capacity guard.
					preSizedTargets := map[sliceTarget]bool{}
					isPreSizedInit := func(expr ast.Expr) bool {
						expr = ast.Unparen(expr)
						if se, ok := expr.(*ast.SliceExpr); ok {
							if t := p.info.TypeOf(se.X); t != nil {
								t = types.Unalias(t)
								if ptr, ok := t.(*types.Pointer); ok {
									t = types.Unalias(ptr.Elem())
								}
								if _, ok := t.(*types.Array); ok {
									return true
								}
							}
						}
						call, ok := expr.(*ast.CallExpr)
						if !ok {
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
							return false
						}
						if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "make" {
							return true
						}
						if fnObj, ok := used(p.info.Uses[id]).(*types.Func); ok && fnObj.Pkg() != nil && fnObj.Pkg().Path() == modulePath+"/internal/poll" {
							switch fnObj.Name() {
							case "MakeSlice", "MakeSliceCap":
								return true
							}
						}
						return false
					}
					recordPreSizedStructLit := func(base *types.Var, rhs ast.Expr) {
						if base == nil {
							return
						}
						rhs = ast.Unparen(rhs)
						if ue, ok := rhs.(*ast.UnaryExpr); ok && ue.Op == token.AND {
							rhs = ast.Unparen(ue.X)
						}
						lit, ok := rhs.(*ast.CompositeLit)
						if !ok {
							return
						}
						for _, elt := range lit.Elts {
							kv, ok := elt.(*ast.KeyValueExpr)
							if !ok || !isPreSizedInit(kv.Value) {
								continue
							}
							if kid, ok := ast.Unparen(kv.Key).(*ast.Ident); ok {
								if f, ok := p.info.Uses[kid].(*types.Var); ok {
									preSizedTargets[sliceTarget{base: base, field: f}] = true
								}
							}
						}
					}
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						switch s := n.(type) {
						case *ast.AssignStmt:
							if (s.Tok == token.DEFINE || s.Tok == token.ASSIGN) && len(s.Lhs) == len(s.Rhs) {
								for i, lhs := range s.Lhs {
									if tgt, ok := targetOf(lhs); ok {
										if isPreSizedInit(s.Rhs[i]) {
											preSizedTargets[tgt] = true
										} else if tgt.field == nil {
											recordPreSizedStructLit(tgt.base, s.Rhs[i])
										}
									}
								}
							}
						case *ast.ValueSpec:
							for i, name := range s.Names {
								if i < len(s.Values) {
									if v, ok := p.info.Defs[name].(*types.Var); ok {
										if isPreSizedInit(s.Values[i]) {
											preSizedTargets[sliceTarget{base: v}] = true
										} else {
											recordPreSizedStructLit(v, s.Values[i])
										}
									}
								}
							}
						}
						return true
					})

					// Collect slice targets guarded by a capacity check (e.g. len(s) == cap(s) or cap(s)-len(s) < ...)
					// inside the function.
					capGuardedTargets := map[sliceTarget]bool{}
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						ifStmt, ok := n.(*ast.IfStmt)
						if !ok {
							return true
						}
						ast.Inspect(ifStmt.Cond, func(cn ast.Node) bool {
							call, ok := cn.(*ast.CallExpr)
							if !ok || len(call.Args) != 1 {
								return true
							}
							id, ok := ast.Unparen(call.Fun).(*ast.Ident)
							if !ok {
								return true
							}
							bi, ok := p.info.Uses[id].(*types.Builtin)
							if !ok || bi.Name() != "cap" {
								return true
							}
							if tgt, ok := targetOf(call.Args[0]); ok {
								capGuardedTargets[tgt] = true
							}
							return true
						})
						return true
					})

					widenedAppend := isWidenedAppendTargetPkg(p.path)

					checkExpr := func(root ast.Node, varBounds map[*types.Var]int64, smallVars map[*types.Var]bool, inUnboundedLoop bool, loopAllocCharged bool, loopLocalVars map[*types.Var]bool) {
						if root == nil {
							return
						}
						var nonEscapingLits map[*ast.FuncLit]bool
						ast.Inspect(root, func(n ast.Node) bool {
							if call, ok := n.(*ast.CallExpr); ok && isSyncOnceCall(p, call) {
								return false
							}
							if call, ok := n.(*ast.CallExpr); ok && isNonEscapingClosureCall(p, call) {
								if lit, ok := ast.Unparen(call.Fun).(*ast.FuncLit); ok {
									if nonEscapingLits == nil {
										nonEscapingLits = map[*ast.FuncLit]bool{}
									}
									nonEscapingLits[lit] = true
								}
								for _, arg := range call.Args {
									if lit, ok := ast.Unparen(arg).(*ast.FuncLit); ok {
										if nonEscapingLits == nil {
											nonEscapingLits = map[*ast.FuncLit]bool{}
										}
										nonEscapingLits[lit] = true
									}
								}
							}
							if id, ok := n.(*ast.Ident); ok && (id.Name == "PollChunk" || id.Name == "Chunk") {
								if c, ok := p.info.Uses[id].(*types.Const); ok && c.Pkg() != nil {
									switch c.Pkg().Path() {
									case storagePath, modulePath + "/internal/runtime/value", modulePath + "/internal/poll":
										byteChunk = id.Pos()
									}
								}
							}
							if widenedAppend && inUnboundedLoop && !loopAllocCharged {
								switch node := n.(type) {
								case *ast.UnaryExpr:
									if node.Op == token.AND {
										if lit, ok := ast.Unparen(node.X).(*ast.CompositeLit); ok {
											typ := p.info.TypeOf(lit)
											if typ != nil && (hasUnboundedTypeParam(typ) || sizes.Sizeof(typ) > 0) {
												if !dirs.consumeEnclosingStmt(file, dirBoundedAlloc, fn.Body, node) {
													allocCount++
													t.Errorf("%v: %s allocates &%s{} inside unbounded loop without poll.BeforeAlloc*/ChargeAlloc* or //ekuma:bounded-alloc", p.fset.Position(node.Pos()), owner, typ)
												}
											}
										}
									}
								case *ast.FuncLit:
									if !nonEscapingLits[node] && isCapturingFuncLit(p, node) {
										if !dirs.consumeEnclosingStmt(file, dirBoundedAlloc, fn.Body, node) {
											allocCount++
											t.Errorf("%v: %s creates capturing closure inside unbounded loop without poll.BeforeAlloc*/ChargeAlloc* or //ekuma:bounded-alloc", p.fset.Position(node.Pos()), owner)
										}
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
							if bi.Name() == "new" {
								if widenedAppend && inUnboundedLoop && !loopAllocCharged {
									typ := p.info.TypeOf(call)
									var elem types.Type
									if ptr, ok := typ.Underlying().(*types.Pointer); ok {
										elem = ptr.Elem()
									}
									if elem != nil && (hasUnboundedTypeParam(elem) || sizes.Sizeof(elem) > 0) {
										if !dirs.consumeEnclosingStmt(file, dirBoundedAlloc, fn.Body, call) {
											allocCount++
											t.Errorf("%v: %s calls new(%s) inside unbounded loop without poll.BeforeAlloc*/ChargeAlloc* or //ekuma:bounded-alloc", p.fset.Position(call.Pos()), owner, elem)
										}
									}
								}
								return true
							}
							if bi.Name() == "append" && !call.Ellipsis.IsValid() {
								if !widenedAppend || !inUnboundedLoop {
									return true
								}
								// Check if the destination slice is local to the loop, pre-sized, or capacity-guarded.
								if tgt, ok := targetOf(call.Args[0]); ok {
									if (tgt.field == nil && loopLocalVars[tgt.base]) || preSizedTargets[tgt] || capGuardedTargets[tgt] {
										return true
									}
								}
								if dirs.consumeEnclosingStmt(file, dirBoundedAlloc, fn.Body, call) {
									return true
								}
								allocCount++
								t.Errorf("%v: %s calls append on %s inside unbounded loop without poll.Append/AppendCap/MakeSliceCap or //ekuma:bounded-alloc", p.fset.Position(call.Pos()), owner, p.info.TypeOf(call))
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
								if !widenedAppend && !checkedSlice(p.path, p.info.TypeOf(call), storageValueObj) {
									return true
								}
								if len(call.Args) == 2 && isFixedSmallArg(p, call.Args[1], roTables, smallVars) {
									return true
								}
								if tgt, ok := targetOf(call.Args[0]); ok && capGuardedTargets[tgt] {
									return true
								}
								if dirs.consumeEnclosingStmt(file, dirBoundedAlloc, fn.Body, call) {
									return true
								}
								allocCount++
								t.Errorf("%v: %s calls variadic append on %s without poll.AppendSlice or //ekuma:bounded-alloc", p.fset.Position(call.Pos()), owner, p.info.TypeOf(call))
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

					var walkBlock func(stmts []ast.Stmt, parentBounds map[*types.Var]int64, parentSmall map[*types.Var]bool, inUnboundedLoop bool, loopAllocCharged bool, parentLoopLocals map[*types.Var]bool)
					walkBlock = func(stmts []ast.Stmt, parentBounds map[*types.Var]int64, parentSmall map[*types.Var]bool, inUnboundedLoop bool, loopAllocCharged bool, parentLoopLocals map[*types.Var]bool) {
						varBounds := maps.Clone(parentBounds)
						if varBounds == nil {
							varBounds = map[*types.Var]int64{}
						}
						smallVars := maps.Clone(parentSmall)
						if smallVars == nil {
							smallVars = map[*types.Var]bool{}
						}
						loopLocals := maps.Clone(parentLoopLocals)
						if loopLocals == nil {
							loopLocals = map[*types.Var]bool{}
						}
						recordLocalDefs := func(st ast.Stmt) {
							if !inUnboundedLoop {
								return
							}
							switch d := st.(type) {
							case *ast.AssignStmt:
								if d.Tok == token.DEFINE {
									for _, lhs := range d.Lhs {
										if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
											if v, ok := p.info.Defs[id].(*types.Var); ok {
												loopLocals[v] = true
											}
										}
									}
								}
							case *ast.DeclStmt:
								if gd, ok := d.Decl.(*ast.GenDecl); ok && gd.Tok == token.VAR {
									for _, spec := range gd.Specs {
										if vs, ok := spec.(*ast.ValueSpec); ok {
											for _, name := range vs.Names {
												if v, ok := p.info.Defs[name].(*types.Var); ok {
													loopLocals[v] = true
												}
											}
										}
									}
								}
							}
						}
						for _, stmt := range stmts {
							recordLocalDefs(stmt)
							if inUnboundedLoop && !loopAllocCharged && stmtChargesAlloc(p, stmt) {
								loopAllocCharged = true
							}
							switch s := stmt.(type) {
							case *ast.IfStmt:
								if s.Init != nil {
									checkExpr(s.Init, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
								}
								checkExpr(s.Cond, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
								thenBounds := maps.Clone(varBounds)
								thenSmall := maps.Clone(smallVars)
								extractVarBounds(s.Cond, true, thenBounds, thenSmall)
								walkBlock(s.Body.List, thenBounds, thenSmall, inUnboundedLoop, loopAllocCharged, loopLocals)
								if s.Else != nil {
									elseBounds := maps.Clone(varBounds)
									elseSmall := maps.Clone(smallVars)
									extractVarBounds(s.Cond, false, elseBounds, elseSmall)
									if blk, ok := s.Else.(*ast.BlockStmt); ok {
										walkBlock(blk.List, elseBounds, elseSmall, inUnboundedLoop, loopAllocCharged, loopLocals)
									} else {
										walkBlock([]ast.Stmt{s.Else}, elseBounds, elseSmall, inUnboundedLoop, loopAllocCharged, loopLocals)
									}
								}
								if bodyExits(s.Body) {
									extractVarBounds(s.Cond, false, varBounds, smallVars)
								}
							case *ast.BlockStmt:
								walkBlock(s.List, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
							case *ast.ForStmt:
								if s.Init != nil {
									checkExpr(s.Init, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
								}
								polls := loopPolls(p, s)
								nextInLoop := inUnboundedLoop || polls
								nextCharged := loopAllocCharged && !polls
								var nextLocals map[*types.Var]bool
								if !polls {
									nextLocals = loopLocals
								}
								checkExpr(s.Cond, varBounds, smallVars, nextInLoop, nextCharged, nextLocals)
								checkExpr(s.Post, varBounds, smallVars, nextInLoop, nextCharged, nextLocals)
								walkBlock(s.Body.List, varBounds, smallVars, nextInLoop, nextCharged, nextLocals)
							case *ast.RangeStmt:
								checkExpr(s.X, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
								polls := loopPolls(p, s)
								nextInLoop := inUnboundedLoop || polls
								nextCharged := loopAllocCharged && !polls
								var nextLocals map[*types.Var]bool
								if !polls {
									nextLocals = loopLocals
								}
								walkBlock(s.Body.List, varBounds, smallVars, nextInLoop, nextCharged, nextLocals)
							case *ast.SwitchStmt:
								if s.Init != nil {
									checkExpr(s.Init, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
								}
								checkExpr(s.Tag, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
								walkBlock(s.Body.List, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
							case *ast.TypeSwitchStmt:
								if s.Init != nil {
									checkExpr(s.Init, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
								}
								checkExpr(s.Assign, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
								walkBlock(s.Body.List, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
							case *ast.CaseClause:
								for _, e := range s.List {
									checkExpr(e, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
								}
								walkBlock(s.Body, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
							case *ast.SelectStmt:
								walkBlock(s.Body.List, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
							case *ast.CommClause:
								checkExpr(s.Comm, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
								walkBlock(s.Body, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
							case *ast.LabeledStmt:
								walkBlock([]ast.Stmt{s.Stmt}, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
							default:
								checkExpr(stmt, varBounds, smallVars, inUnboundedLoop, loopAllocCharged, loopLocals)
								if as, ok := stmt.(*ast.AssignStmt); ok && (as.Tok == token.DEFINE || as.Tok == token.ASSIGN) && len(as.Lhs) == len(as.Rhs) {
									for j, lhs := range as.Lhs {
										if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
											var v *types.Var
											if def, ok := p.info.Defs[id].(*types.Var); ok {
												v = def
											} else if use, ok := p.info.Uses[id].(*types.Var); ok {
												v = use
											}
											if v != nil {
												if isFixedSmallArg(p, as.Rhs[j], roTables, smallVars) {
													smallVars[v] = true
												} else {
													delete(smallVars, v)
												}
											}
										}
									}
								}
							}
						}
					}
					walkBlock(fn.Body.List, nil, nil, false, false, nil)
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
			checkBoundedFixedSizeArrayAllocs(t, prog, dirs, false)
			checkBoundedFmtStringArgs(t, prog, dirs, false)
			checkBoundedStringConcat(t, prog, dirs, false)
			dirs.reportErrors(t, dirBoundedAlloc, dirBoundedBulk)
		}
	})
}

func checkBoundedFixedSizeArrayAllocsPkg(p *checkedPackage, sizes types.Sizes, dirs *directiveIndex) []string {
	var errs []string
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
			checkArrType := func(node ast.Node, typ types.Type) {
				if typ == nil {
					return
				}
				arr, ok := typ.Underlying().(*types.Array)
				if !ok || hasUnboundedTypeParam(arr) {
					return
				}
				sz := sizes.Sizeof(arr)
				if sz <= int64(poll.Interval) {
					return
				}
				if dirs.consumeEnclosingStmt(file, dirBoundedAlloc, fn.Body, node) {
					return
				}
				errs = append(errs, fmt.Sprintf("%v: %s allocates fixed-size array %s (%d bytes > %d) without //ekuma:bounded-alloc",
					p.fset.Position(node.Pos()), owner, typ, sz, poll.Interval))
			}

			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					if isSyncOnceCall(p, n) {
						return false
					}
					if len(n.Args) == 1 {
						if id, ok := ast.Unparen(n.Fun).(*ast.Ident); ok {
							if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "new" {
								if ptr, ok := p.info.TypeOf(n).Underlying().(*types.Pointer); ok {
									checkArrType(n, ptr.Elem())
								}
							}
						}
					}
				case *ast.ValueSpec:
					for i, name := range n.Names {
						if i < len(n.Values) {
							if _, isLit := ast.Unparen(n.Values[i]).(*ast.CompositeLit); isLit {
								continue
							}
						}
						if obj := p.info.Defs[name]; obj != nil {
							checkArrType(name, obj.Type())
						}
					}
				case *ast.CompositeLit:
					checkArrType(n, p.info.TypeOf(n))
				}
				return true
			})
		}
	}
	return errs
}

func checkBoundedFixedSizeArrayAllocs(t *testing.T, prog *program, dirs *directiveIndex, report bool) {
	t.Helper()
	sizes := types.SizesFor("gc", prog.goarch)
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isLoopPollingTargetPkg(p.path) {
			continue
		}
		errs := checkBoundedFixedSizeArrayAllocsPkg(p, sizes, dirs)
		if report {
			for _, msg := range errs {
				t.Error(msg)
			}
		}
	}
}

// TestBoundedFixedSizeArrayAllocs checks that functions in JS-input-facing packages do not
// allocate local fixed-size arrays larger than poll.Interval (64 KiB) without //ekuma:bounded-alloc.
func TestBoundedFixedSizeArrayAllocs(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var dirs *directiveIndex
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !isLoopPollingTargetPkg(p.path) {
				continue
			}
			if dirs == nil {
				dirs = newDirectiveIndex(p.fset)
			}
		}
		if dirs == nil {
			return
		}
		checkBoundedFixedSizeArrayAllocs(t, prog, dirs, true)
	})
}

func TestBoundedFixedSizeArrayAllocsUnit(t *testing.T) {
	t.Parallel()

	run := func(t *testing.T, goarch, src string) ([]string, *directiveIndex) {
		t.Helper()
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "sample.go", src, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse failed: %v", err)
		}
		sizes := types.SizesFor("gc", goarch)
		info := types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Instances:  map[*ast.Ident]types.Instance{},
		}
		cfg := types.Config{
			Sizes: sizes,
		}
		pkg, err := cfg.Check(modulePath+"/internal/testpkg", fset, []*ast.File{file}, &info)
		if err != nil {
			t.Fatalf("typecheck failed: %v", err)
		}
		cp := checkedPackage{
			path:  modulePath + "/internal/testpkg",
			pkg:   pkg,
			fset:  fset,
			files: []*ast.File{file},
			info:  info,
		}
		dirs := newDirectiveIndex(fset)
		errs := checkBoundedFixedSizeArrayAllocsPkg(&cp, sizes, dirs)
		return errs, dirs
	}

	for _, goarch := range []string{"amd64", "386"} {
		t.Run(goarch, func(t *testing.T) {
			t.Run("oversized_var_fails", func(t *testing.T) {
				errs, _ := run(t, goarch, `package testpkg
func f() {
	var counts [65536]int
	_ = counts
}
`)
				if len(errs) != 1 {
					t.Errorf("expected 1 error for [65536]int on %s, got %d: %v", goarch, len(errs), errs)
				}
			})

			t.Run("oversized_composite_and_new_fail", func(t *testing.T) {
				errs, _ := run(t, goarch, `package testpkg
func f() {
	a := [65536]int{}
	b := new([65536]int)
	_, _ = a, b
}
`)
				if len(errs) != 2 {
					t.Errorf("expected 2 errors on %s, got %d: %v", goarch, len(errs), errs)
				}
			})

			t.Run("small_array_passes", func(t *testing.T) {
				errs, _ := run(t, goarch, `package testpkg
func f() {
	var buf [4096]byte
	_ = buf
}
`)
				if len(errs) != 0 {
					t.Errorf("expected 0 errors for [4096]byte on %s, got %v", goarch, errs)
				}
			})

			t.Run("annotated_oversized_passes_and_stale_detected", func(t *testing.T) {
				errs, dirs := run(t, goarch, `package testpkg
func f() {
	//ekuma:bounded-alloc pre-charged with BeforeAllocFor
	var counts [65536]int
	//ekuma:bounded-alloc stale directive on small array
	var buf [4096]byte
	_, _ = counts, buf
}
`)
				if len(errs) != 0 {
					t.Errorf("expected 0 alloc errors on %s, got %v", goarch, errs)
				}
				unused := 0
				for _, d := range dirs.byKind[dirBoundedAlloc] {
					if !d.used {
						unused++
					}
				}
				if unused != 1 {
					t.Errorf("expected 1 unused/stale bounded-alloc directive on %s, got %d", goarch, unused)
				}
			})
		})
	}
}

func isBoundedDisplayOrFormatCall(p *checkedPackage, call *ast.CallExpr) bool {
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
		return false
	}
	fobj, ok := used(p.info.Uses[id]).(*types.Func)
	if !ok || fobj.Pkg() == nil {
		return false
	}
	pkgPath := fobj.Pkg().Path()
	name := fobj.Name()
	switch pkgPath {
	case "strconv":
		switch name {
		case "Itoa", "FormatInt", "FormatUint", "FormatFloat", "FormatBool", "QuoteRune":
			return true
		}
	case modulePath:
		if recv := fobj.Signature().Recv(); recv != nil {
			if nt := namedType(recv.Type()); nt != nil && nt.Obj().Name() == "Type" && name == "String" {
				return true
			}
		}
	case modulePath + "/internal/wtf8":
		return name == "DisplayUTF8"
	case modulePath + "/internal/parser":
		return name == "formatErrorToken" || name == "formatErrorWTF8"
	case modulePath + "/internal/intl/calendar":
		if recv := fobj.Signature().Recv(); recv != nil {
			if nt := namedType(recv.Type()); nt != nil && nt.Obj().Name() == "monthCode" && name == "String" {
				return true
			}
		}
		return name == "clipMessageArg"
	case modulePath + "/internal/runtime/internal/heap":
		switch name {
		case "DisplayString", "ClipFrameName":
			return true
		case "Clip":
			if len(call.Args) == 3 {
				if tv, ok := p.info.Types[call.Args[1]]; ok && tv.Value != nil && tv.Value.Kind() == constant.Int {
					if n, ok := constant.Int64Val(tv.Value); ok && n >= 0 && n <= int64(poll.Interval) {
						if stv, ok := p.info.Types[call.Args[2]]; ok && stv.Value != nil && stv.Value.Kind() == constant.String {
							return true
						}
					}
				}
			}
		}
	case modulePath + "/internal/runtime/value":
		return name == "DisplayString"
	case modulePath + "/internal/runtime/engine":
		return name == "DisplayString" || name == "DisplayKey"
	case modulePath + "/internal/numconv":
		return name == "NumberToString"
	case modulePath + "/internal/bytecode":
		if recv := fobj.Signature().Recv(); recv != nil {
			if nt := namedType(recv.Type()); nt != nil && nt.Obj().Name() == "Opcode" && name == "String" {
				return true
			}
		}
	case modulePath + "/internal/unicode/unicodeversion":
		if recv := fobj.Signature().Recv(); recv != nil {
			if nt := namedType(recv.Type()); nt != nil && nt.Obj().Name() == "Version" && name == "String" {
				return true
			}
		}
	case modulePath + "/internal/temporal":
		if recv := fobj.Signature().Recv(); recv != nil {
			if nt := namedType(recv.Type()); nt != nil && nt.Obj().Name() == "Unit" && name == "String" {
				return true
			}
		}
	}
	return false
}

// collectConstStringParams returns unexported function/method string parameters in p
// that are provably only ever passed compile-time constant strings across all calls in p.
func collectConstStringParams(p *checkedPackage) map[*types.Var]bool {
	type funcEntry struct {
		fn     *types.Func
		params []*types.Var // nil for non-string params
	}
	funcs := map[*types.Func]*funcEntry{}
	for _, file := range p.files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			fobj, ok := p.info.Defs[fn.Name].(*types.Func)
			if !ok || fobj.Exported() {
				continue
			}
			sig, ok := fobj.Type().(*types.Signature)
			if !ok || sig.Params().Len() == 0 {
				continue
			}
			nParams := sig.Params().Len()
			if sig.Variadic() {
				nParams--
			}
			if nParams == 0 {
				continue
			}
			hasStr := false
			params := make([]*types.Var, nParams)
			for i := 0; i < nParams; i++ {
				pv := sig.Params().At(i)
				if isStringUnderlying(pv.Type()) {
					params[i] = pv
					hasStr = true
				}
			}
			if hasStr {
				funcs[fobj] = &funcEntry{fn: fobj, params: params}
			}
		}
	}
	if len(funcs) == 0 {
		return nil
	}

	// Disqualify any function whose value is referenced outside a direct call expression.
	called := map[*types.Func]bool{}
	callSites := map[*types.Func][]*ast.CallExpr{}
	nonCallRef := map[*types.Func]bool{}

	for _, file := range p.files {
		for _, decl := range file.Decls {
			ast.Inspect(decl, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.CallExpr:
					var id *ast.Ident
					switch fun := ast.Unparen(node.Fun).(type) {
					case *ast.Ident:
						id = fun
					case *ast.SelectorExpr:
						id = fun.Sel
					case *ast.IndexExpr:
						switch x := ast.Unparen(fun.X).(type) {
						case *ast.Ident:
							id = x
						case *ast.SelectorExpr:
							id = x.Sel
						}
					case *ast.IndexListExpr:
						switch x := ast.Unparen(fun.X).(type) {
						case *ast.Ident:
							id = x
						case *ast.SelectorExpr:
							id = x.Sel
						}
					}
					if id != nil {
						if fobj, ok := used(p.info.Uses[id]).(*types.Func); ok && funcs[fobj] != nil {
							called[fobj] = true
							callSites[fobj] = append(callSites[fobj], node)
						}
					}
				}
				return true
			})
		}
	}

	// Mark any identifier referencing a tracked func that is NOT the Fun ident of a CallExpr.
	callFunIdents := map[*ast.Ident]bool{}
	for _, sites := range callSites {
		for _, c := range sites {
			switch fun := ast.Unparen(c.Fun).(type) {
			case *ast.Ident:
				callFunIdents[fun] = true
			case *ast.SelectorExpr:
				callFunIdents[fun.Sel] = true
			case *ast.IndexExpr:
				switch x := ast.Unparen(fun.X).(type) {
				case *ast.Ident:
					callFunIdents[x] = true
				case *ast.SelectorExpr:
					callFunIdents[x.Sel] = true
				}
			case *ast.IndexListExpr:
				switch x := ast.Unparen(fun.X).(type) {
				case *ast.Ident:
					callFunIdents[x] = true
				case *ast.SelectorExpr:
					callFunIdents[x.Sel] = true
				}
			}
		}
	}
	for _, file := range p.files {
		for _, decl := range file.Decls {
			ast.Inspect(decl, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && !callFunIdents[id] {
					if fobj, ok := used(p.info.Uses[id]).(*types.Func); ok && funcs[fobj] != nil {
						nonCallRef[fobj] = true
					}
				}
				return true
			})
		}
	}

	// Start with every string param of every called, non-escaping unexported func as candidate,
	// then iteratively prune any param that receives a non-constant, non-candidate argument.
	constParams := map[*types.Var]bool{}
	for fobj, fe := range funcs {
		if !called[fobj] || nonCallRef[fobj] {
			continue
		}
		for _, pv := range fe.params {
			if pv != nil {
				constParams[pv] = true
			}
		}
	}
	var isConstArg func(e ast.Expr, depth int) bool
	isConstArg = func(e ast.Expr, depth int) bool {
		if e == nil || depth > 4 {
			return false
		}
		e = ast.Unparen(e)
		if tv, ok := p.info.Types[e]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
			return true
		}
		if id, ok := e.(*ast.Ident); ok {
			if av, ok := p.info.Uses[id].(*types.Var); ok && constParams[av] {
				return true
			}
		}
		if bin, ok := e.(*ast.BinaryExpr); ok && bin.Op == token.ADD && isStringUnderlying(p.info.TypeOf(bin)) {
			return isConstArg(bin.X, depth+1) && isConstArg(bin.Y, depth+1)
		}
		return false
	}
	changed := true
	for changed {
		changed = false
		for fobj, fe := range funcs {
			if !called[fobj] || nonCallRef[fobj] {
				continue
			}
			for i, pv := range fe.params {
				if pv == nil || !constParams[pv] {
					continue
				}
				okAll := true
				for _, call := range callSites[fobj] {
					if i >= len(call.Args) || !isConstArg(call.Args[i], 0) {
						okAll = false
						break
					}
				}
				if !okAll {
					delete(constParams, pv)
					changed = true
				}
			}
		}
	}
	return constParams
}

func isBoundedStringExpr(p *checkedPackage, expr ast.Expr, roTables map[*types.Var]int64, roStrTables map[*types.Var]bool, constRetFuncs map[*types.Func]bool, smallVars map[*types.Var]bool, depth int) bool {
	if expr == nil || depth > 8 {
		return false
	}
	const maxSmall = int64(poll.Interval)
	expr = ast.Unparen(expr)
	if isBoundedSpanType(p.info.TypeOf(expr)) {
		return true
	}
	if tv, ok := p.info.Types[expr]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
		return true
	}
	switch e := expr.(type) {
	case *ast.Ident:
		if v, ok := p.info.Uses[e].(*types.Var); ok {
			if smallVars[v] {
				return true
			}
			if n, ok := roTables[v]; ok && n <= maxSmall {
				return true
			}
		}
	case *ast.IndexExpr:
		if id, ok := ast.Unparen(e.X).(*ast.Ident); ok {
			if v, ok := p.info.Uses[id].(*types.Var); ok && roStrTables[v] {
				return true
			}
		}
	case *ast.CallExpr:
		if len(e.Args) == 1 && p.info.Types[e.Fun].IsType() {
			arg := ast.Unparen(e.Args[0])
			if argTyp := p.info.TypeOf(arg); argTyp != nil {
				if b, ok := argTyp.Underlying().(*types.Basic); ok && (b.Info()&types.IsInteger) != 0 {
					return true
				}
				if isBoundedSpanType(argTyp) {
					return true
				}
			}
			if isBoundedStringExpr(p, arg, roTables, roStrTables, constRetFuncs, smallVars, depth+1) {
				return true
			}
			// Conversion from a fixed-size byte/rune array slice (e.g. string(buf[:n])).
			if se, ok := arg.(*ast.SliceExpr); ok {
				if t := p.info.TypeOf(se.X); t != nil {
					t = types.Unalias(t)
					if ptr, ok := t.(*types.Pointer); ok {
						t = types.Unalias(ptr.Elem())
					}
					if arr, ok := t.(*types.Array); ok && arr.Len() <= maxSmall {
						return true
					}
				}
			}
			return false
		}
		if isBoundedDisplayOrFormatCall(p, e) {
			return true
		}
		var cid *ast.Ident
		switch fun := ast.Unparen(e.Fun).(type) {
		case *ast.Ident:
			cid = fun
		case *ast.SelectorExpr:
			cid = fun.Sel
		}
		if cid != nil {
			if fobj, ok := used(p.info.Uses[cid]).(*types.Func); ok && constRetFuncs[fobj] {
				return true
			}
		}
		return false
	case *ast.SliceExpr:
		if isBoundedStringExpr(p, e.X, roTables, roStrTables, constRetFuncs, smallVars, depth+1) {
			return true
		}
		if e.High != nil {
			constInt := func(x ast.Expr) (int64, bool) {
				if x == nil {
					return 0, false
				}
				tv, ok := p.info.Types[x]
				if !ok || tv.Value == nil || tv.Value.Kind() != constant.Int {
					return 0, false
				}
				return constant.Int64Val(tv.Value)
			}
			if e.Low == nil {
				if hi, ok := constInt(e.High); ok && hi >= 0 && hi <= maxSmall {
					return true
				}
			}
			if e.Low != nil {
				if loID, ok := ast.Unparen(e.Low).(*ast.Ident); ok {
					if loVar, ok := p.info.Uses[loID].(*types.Var); ok {
						if bin, ok := ast.Unparen(e.High).(*ast.BinaryExpr); ok && bin.Op == token.ADD {
							if xid, ok := ast.Unparen(bin.X).(*ast.Ident); ok && p.info.Uses[xid] == loVar {
								if v, ok := constInt(bin.Y); ok && v >= 0 && v <= maxSmall {
									return true
								}
							}
							if yid, ok := ast.Unparen(bin.Y).(*ast.Ident); ok && p.info.Uses[yid] == loVar {
								if v, ok := constInt(bin.X); ok && v >= 0 && v <= maxSmall {
									return true
								}
							}
						}
					}
				}
			}
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD && isStringUnderlying(p.info.TypeOf(e)) {
			return isBoundedStringExpr(p, e.X, roTables, roStrTables, constRetFuncs, smallVars, depth+1) &&
				isBoundedStringExpr(p, e.Y, roTables, roStrTables, constRetFuncs, smallVars, depth+1)
		}
	}
	return false
}

// collectReadOnlyStringTables returns read-only package-level arrays/slices/maps in p
// whose composite literal elements are all compile-time string constants.
func collectReadOnlyStringTables(p *checkedPackage, roTables map[*types.Var]int64) map[*types.Var]bool {
	if len(roTables) == 0 {
		return nil
	}
	out := map[*types.Var]bool{}
	for _, file := range p.files {
		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.VAR {
				continue
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok || len(vs.Names) != len(vs.Values) {
					continue
				}
				for i, name := range vs.Names {
					v, ok := p.info.Defs[name].(*types.Var)
					if !ok {
						continue
					}
					if _, isRO := roTables[v]; !isRO {
						continue
					}
					lit, ok := ast.Unparen(vs.Values[i]).(*ast.CompositeLit)
					if !ok {
						continue
					}
					allConstStr := len(lit.Elts) > 0
					for _, elt := range lit.Elts {
						val := elt
						if kv, ok := elt.(*ast.KeyValueExpr); ok {
							val = kv.Value
						}
						tv, ok := p.info.Types[val]
						if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
							allConstStr = false
							break
						}
					}
					if allConstStr {
						out[v] = true
					}
				}
			}
		}
	}
	return out
}

// collectBoundedReturnFuncs returns functions/methods in p whose single string return value
// is provably bounded on every return statement (compile-time string constants, read-only
// string table lookups, or bounded display/format calls).
func collectBoundedReturnFuncs(p *checkedPackage, roTables map[*types.Var]int64, roStrTables map[*types.Var]bool) map[*types.Func]bool {
	out := map[*types.Func]bool{}
	for _, file := range p.files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			fobj, ok := p.info.Defs[fn.Name].(*types.Func)
			if !ok {
				continue
			}
			sig, ok := fobj.Type().(*types.Signature)
			if !ok || sig.Results().Len() != 1 || !isStringUnderlying(sig.Results().At(0).Type()) {
				continue
			}
			hasReturn := false
			allBounded := true
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if _, isLit := n.(*ast.FuncLit); isLit {
					return false
				}
				ret, ok := n.(*ast.ReturnStmt)
				if !ok {
					return true
				}
				hasReturn = true
				if len(ret.Results) != 1 || !isBoundedStringExpr(p, ret.Results[0], roTables, roStrTables, nil, nil, 0) {
					allBounded = false
					return false
				}
				return true
			})
			if hasReturn && allBounded {
				out[fobj] = true
			}
		}
	}
	return out
}

func walkBoundedStringStmts(
	p *checkedPackage,
	stmts []ast.Stmt,
	roTables map[*types.Var]int64,
	roStrTables map[*types.Var]bool,
	constRetFuncs map[*types.Func]bool,
	parentSmall map[*types.Var]bool,
	checkNode func(node ast.Node, smallVars map[*types.Var]bool),
) {
	smallVars := maps.Clone(parentSmall)
	if smallVars == nil {
		smallVars = map[*types.Var]bool{}
	}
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
	extractSmallLenVars := func(cond ast.Expr, positive bool, target map[*types.Var]bool) {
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
					if bound, ok := constInt(bin.Y); ok && bound >= 0 && bound <= int64(poll.Interval) {
						target[v] = true
					}
				}
			case token.GTR, token.GEQ:
				if v := extractLenVar(bin.Y); v != nil {
					if bound, ok := constInt(bin.X); ok && bound >= 0 && bound <= int64(poll.Interval) {
						target[v] = true
					}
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

	for _, stmt := range stmts {
		switch s := stmt.(type) {
		case *ast.IfStmt:
			if s.Init != nil {
				walkBoundedStringStmts(p, []ast.Stmt{s.Init}, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
			}
			checkNode(s.Cond, smallVars)
			thenSmall := maps.Clone(smallVars)
			extractSmallLenVars(s.Cond, true, thenSmall)
			walkBoundedStringStmts(p, s.Body.List, roTables, roStrTables, constRetFuncs, thenSmall, checkNode)
			if s.Else != nil {
				elseSmall := maps.Clone(smallVars)
				extractSmallLenVars(s.Cond, false, elseSmall)
				if blk, ok := s.Else.(*ast.BlockStmt); ok {
					walkBoundedStringStmts(p, blk.List, roTables, roStrTables, constRetFuncs, elseSmall, checkNode)
				} else {
					walkBoundedStringStmts(p, []ast.Stmt{s.Else}, roTables, roStrTables, constRetFuncs, elseSmall, checkNode)
				}
			}
			if bodyExits(s.Body) {
				extractSmallLenVars(s.Cond, false, smallVars)
			}
		case *ast.BlockStmt:
			walkBoundedStringStmts(p, s.List, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
		case *ast.ForStmt:
			if s.Init != nil {
				walkBoundedStringStmts(p, []ast.Stmt{s.Init}, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
			}
			checkNode(s.Cond, smallVars)
			checkNode(s.Post, smallVars)
			walkBoundedStringStmts(p, s.Body.List, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
		case *ast.RangeStmt:
			checkNode(s.X, smallVars)
			walkBoundedStringStmts(p, s.Body.List, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
		case *ast.SwitchStmt:
			if s.Init != nil {
				walkBoundedStringStmts(p, []ast.Stmt{s.Init}, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
			}
			checkNode(s.Tag, smallVars)
			walkBoundedStringStmts(p, s.Body.List, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
		case *ast.TypeSwitchStmt:
			if s.Init != nil {
				walkBoundedStringStmts(p, []ast.Stmt{s.Init}, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
			}
			checkNode(s.Assign, smallVars)
			walkBoundedStringStmts(p, s.Body.List, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
		case *ast.CaseClause:
			for _, e := range s.List {
				checkNode(e, smallVars)
			}
			walkBoundedStringStmts(p, s.Body, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
		case *ast.SelectStmt:
			walkBoundedStringStmts(p, s.Body.List, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
		case *ast.CommClause:
			checkNode(s.Comm, smallVars)
			walkBoundedStringStmts(p, s.Body, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
		case *ast.LabeledStmt:
			walkBoundedStringStmts(p, []ast.Stmt{s.Stmt}, roTables, roStrTables, constRetFuncs, smallVars, checkNode)
		default:
			checkNode(stmt, smallVars)
			if as, ok := stmt.(*ast.AssignStmt); ok && (as.Tok == token.DEFINE || as.Tok == token.ASSIGN) && len(as.Lhs) == len(as.Rhs) {
				for j, lhs := range as.Lhs {
					if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
						var v *types.Var
						if def, ok := p.info.Defs[id].(*types.Var); ok {
							v = def
						} else if use, ok := p.info.Uses[id].(*types.Var); ok {
							v = use
						}
						if v != nil {
							if isBoundedStringExpr(p, as.Rhs[j], roTables, roStrTables, constRetFuncs, smallVars, 0) {
								smallVars[v] = true
							} else {
								delete(smallVars, v)
							}
						}
					}
				}
			}
		}
	}
}

func checkBoundedFmtStringArgsPkg(p *checkedPackage, dirs *directiveIndex) []string {
	var errs []string
	roTables := collectReadOnlyPkgTables(p)
	roStrTables := collectReadOnlyStringTables(p, roTables)
	constRetFuncs := collectBoundedReturnFuncs(p, roTables, roStrTables)
	onceOnly := collectOnceOnlyFuncs(p)
	constParams := collectConstStringParams(p)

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
			walkBoundedStringStmts(p, fn.Body.List, roTables, roStrTables, constRetFuncs, constParams, func(root ast.Node, smallVars map[*types.Var]bool) {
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
					}
					if id == nil {
						return true
					}
					fobj, ok := used(p.info.Uses[id]).(*types.Func)
					if !ok || fobj.Pkg() == nil || fobj.Pkg().Path() != "fmt" {
						return true
					}
					var argStart int
					switch fobj.Name() {
					case "Sprintf", "Errorf":
						argStart = 1
					case "Appendf":
						argStart = 2
					default:
						return true
					}
					if len(call.Args) <= argStart {
						return true
					}
					hasUnbounded := false
					for _, arg := range call.Args[argStart:] {
						if !isStringUnderlying(p.info.TypeOf(arg)) {
							continue
						}
						if !isBoundedStringExpr(p, arg, roTables, roStrTables, constRetFuncs, smallVars, 0) {
							hasUnbounded = true
							break
						}
					}
					if !hasUnbounded {
						return true
					}
					if dirs.consumeEnclosingStmt(file, dirBoundedAlloc, fn.Body, call) ||
						dirs.consumeEnclosingStmt(file, dirBoundedStdlib, fn.Body, call) {
						return true
					}
					errs = append(errs, fmt.Sprintf("%v: %s calls fmt.%s with unbounded string argument; use wtf8.DisplayUTF8 or annotate with //ekuma:bounded-alloc",
						p.fset.Position(call.Pos()), owner, fobj.Name()))
					return true
				})
			})
		}
	}
	return errs
}

func checkBoundedFmtStringArgs(t *testing.T, prog *program, dirs *directiveIndex, report bool) {
	t.Helper()
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isBulkStdlibTargetPkg(p.path) {
			continue
		}
		errs := checkBoundedFmtStringArgsPkg(p, dirs)
		if report {
			for _, msg := range errs {
				t.Error(msg)
			}
		}
	}
}

// TestBoundedFmtStringArgs checks that fmt.Sprintf, fmt.Errorf, and fmt.Appendf calls
// in JS-input-facing packages do not format unbounded string arguments without
// wtf8.DisplayUTF8 or an audited //ekuma:bounded-alloc or //ekuma:bounded-stdlib directive.
func TestBoundedFmtStringArgs(t *testing.T) {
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
		}
		if dirs == nil {
			return
		}
		checkBoundedFmtStringArgs(t, prog, dirs, true)
	})
}

func checkBoundedStringConcatPkg(p *checkedPackage, dirs *directiveIndex) []string {
	var errs []string
	roTables := collectReadOnlyPkgTables(p)
	roStrTables := collectReadOnlyStringTables(p, roTables)
	constRetFuncs := collectBoundedReturnFuncs(p, roTables, roStrTables)
	onceOnly := collectOnceOnlyFuncs(p)
	constParams := collectConstStringParams(p)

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
			visitedAdd := map[*ast.BinaryExpr]bool{}
			walkBoundedStringStmts(p, fn.Body.List, roTables, roStrTables, constRetFuncs, constParams, func(root ast.Node, smallVars map[*types.Var]bool) {
				if root == nil {
					return
				}
				ast.Inspect(root, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && isSyncOnceCall(p, call) {
						return false
					}
					bin, ok := n.(*ast.BinaryExpr)
					if !ok || bin.Op != token.ADD || visitedAdd[bin] {
						return true
					}
					if !isStringUnderlying(p.info.TypeOf(bin)) {
						return true
					}
					if tv, ok := p.info.Types[bin]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
						return false
					}
					var operands []ast.Expr
					var flatten func(e ast.Expr)
					flatten = func(e ast.Expr) {
						e = ast.Unparen(e)
						if b, ok := e.(*ast.BinaryExpr); ok && b.Op == token.ADD && isStringUnderlying(p.info.TypeOf(b)) {
							visitedAdd[b] = true
							flatten(b.X)
							flatten(b.Y)
							return
						}
						operands = append(operands, e)
					}
					flatten(bin)
					allBounded := true
					for _, op := range operands {
						if !isBoundedStringExpr(p, op, roTables, roStrTables, constRetFuncs, smallVars, 0) {
							allBounded = false
							break
						}
					}
					if !allBounded {
						if !dirs.consumeEnclosingStmt(file, dirBoundedAlloc, fn.Body, bin) {
							errs = append(errs, fmt.Sprintf("%v: %s concatenates unbounded string with +; use AffixString/ConcatStrings/poll.StringBuilder/wtf8.DisplayUTF8 or annotate with //ekuma:bounded-alloc",
								p.fset.Position(bin.Pos()), owner))
						}
					}
					return true
				})
			})
		}
	}
	return errs
}

func checkBoundedStringConcat(t *testing.T, prog *program, dirs *directiveIndex, report bool) {
	t.Helper()
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isBulkStdlibTargetPkg(p.path) {
			continue
		}
		errs := checkBoundedStringConcatPkg(p, dirs)
		if report {
			for _, msg := range errs {
				t.Error(msg)
			}
		}
	}
}

// TestBoundedStringConcat checks that dynamic string + concatenations in
// JS-input-facing packages only combine provably bounded operands unless annotated
// with //ekuma:bounded-alloc.
func TestBoundedStringConcat(t *testing.T) {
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
		}
		if dirs == nil {
			return
		}
		checkBoundedStringConcat(t, prog, dirs, true)
	})
}

func newUnitCheckedPkg(t *testing.T, pkgPath, src string) (checkedPackage, *directiveIndex) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "sample.go", src, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}

	stubPkgs := map[string]string{
		"cmp": `package cmp
type Ordered interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr |
		~float32 | ~float64 |
		~string
}
func Compare[T Ordered](x, y T) int { return 0 }
`,
		"fmt": `package fmt
func Sprintf(format string, a ...any) string { return "" }
func Errorf(format string, a ...any) error { return nil }
func Appendf(b []byte, format string, a ...any) []byte { return b }
`,
		"strconv": `package strconv
func Itoa(i int) string { return "" }
func QuoteRune(r rune) string { return "" }
`,
		"bytes": `package bytes
func SplitAfter(s, sep []byte) [][]byte { return nil }
func SplitAfterN(s, sep []byte, n int) [][]byte { return nil }
func SplitSeq(s, sep []byte) func(func([]byte) bool) { return nil }
func SplitAfterSeq(s, sep []byte) func(func([]byte) bool) { return nil }
func FieldsSeq(s []byte) func(func([]byte) bool) { return nil }
func FieldsFuncSeq(s []byte, f func(rune) bool) func(func([]byte) bool) { return nil }
func Lines(s []byte) func(func([]byte) bool) { return nil }
`,
		"math/big": `package big
type Word uint
type Int struct{}
func (x *Int) Cmp(y *Int) int { return 0 }
func (x *Int) CmpAbs(y *Int) int { return 0 }
func (z *Int) SetBits(abs []Word) *Int { return z }
func (x *Int) TrailingZeroBits() uint { return 0 }
`,
		"strings": `package strings
func Compare(a, b string) int { return 0 }
func SplitSeq(s, sep string) func(func(string) bool) { return nil }
func SplitAfterSeq(s, sep string) func(func(string) bool) { return nil }
func FieldsSeq(s string) func(func(string) bool) { return nil }
func FieldsFuncSeq(s string, f func(rune) bool) func(func(string) bool) { return nil }
func Lines(s string) func(func(string) bool) { return nil }
`,
		modulePath + "/internal/wtf8": `package wtf8
type String string
type Chunk string
func DisplayUTF8[S ~string](s S) string { return "" }
`,
	}
	checked := map[string]*types.Package{}
	imp := importerFunc(func(path string) (*types.Package, error) {
		if p := checked[path]; p != nil {
			return p, nil
		}
		code, ok := stubPkgs[path]
		if !ok {
			return nil, fmt.Errorf("unexpected import %q", path)
		}
		f, err := parser.ParseFile(fset, path+".go", code, 0)
		if err != nil {
			return nil, err
		}
		var cfg types.Config
		p, err := cfg.Check(path, fset, []*ast.File{f}, nil)
		if err != nil {
			return nil, err
		}
		checked[path] = p
		return p, nil
	})

	info := types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Instances:  map[*ast.Ident]types.Instance{},
	}
	cfg := types.Config{
		Importer: imp,
		Sizes:    types.SizesFor("gc", "amd64"),
	}
	pkg, err := cfg.Check(pkgPath, fset, []*ast.File{file}, &info)
	if err != nil {
		t.Fatalf("typecheck failed: %v", err)
	}
	cp := checkedPackage{
		path:  pkgPath,
		pkg:   pkg,
		fset:  fset,
		files: []*ast.File{file},
		info:  info,
	}
	dirs := newDirectiveIndex(fset)
	dirs.addFile(file)
	return cp, dirs
}

func TestBoundedCompareStdlibCallsUnit(t *testing.T) {
	t.Parallel()

	t.Run("unannotated_string_compares_fail", func(t *testing.T) {
		cp, dirs := newUnitCheckedPkg(t, modulePath+"/internal/testpkg", `package testpkg
import (
	"cmp"
	"strings"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)
func f(a, b string, x, y wtf8.String) int {
	_ = strings.Compare(a, b)
	_ = cmp.Compare(a, b)
	_ = cmp.Compare[string](a, b)
	return cmp.Compare(x, y)
}
`)
		errs := checkBoundedBulkStdlibCallsPkg(&cp, dirs, nil)
		if len(errs) != 4 {
			t.Errorf("expected 4 errors for unannotated string compares, got %d: %v", len(errs), errs)
		}
	})

	t.Run("numeric_const_and_annotated_pass", func(t *testing.T) {
		cp, dirs := newUnitCheckedPkg(t, modulePath+"/internal/testpkg", `package testpkg
import (
	"cmp"
	"strings"
)
func f(a, b string, x, y int) int {
	_ = cmp.Compare(x, y)
	_ = cmp.Compare[int](x, y)
	_ = strings.Compare(a, "short")
	_ = cmp.Compare(a, "short")
	//ekuma:bounded-stdlib 2-byte BCP47 key
	_ = strings.Compare(a, b)
	//ekuma:bounded-stdlib bounded zone name
	_ = cmp.Compare(a, b)
	//ekuma:bounded-stdlib stale directive on numeric compare
	return cmp.Compare(x, y)
}
`)
		errs := checkBoundedBulkStdlibCallsPkg(&cp, dirs, nil)
		if len(errs) != 0 {
			t.Errorf("expected 0 errors, got %v", errs)
		}
		unused := 0
		for _, d := range dirs.byKind[dirBoundedStdlib] {
			if !d.used {
				unused++
			}
		}
		if unused != 1 {
			t.Errorf("expected 1 stale bounded-stdlib directive, got %d", unused)
		}
	})
}

func TestPollPackageMakeBoundaryUnit(t *testing.T) {
	t.Parallel()

	t.Run("raw_make_outside_allowlist_fails", func(t *testing.T) {
		cp, _ := newUnitCheckedPkg(t, modulePath+"/internal/poll", `package poll
func badSlice[E any](n int) []E {
	return make([]E, n)
}
func badMap(n int) map[string]int {
	return make(map[string]int, n)
}
func okUnsizedMap() map[string]int {
	return make(map[string]int)
}
func MakeSlice[E any](n int) []E {
	return make([]E, n)
}
`)
		allow := map[string]string{
			"poll.MakeSlice": "accounted primitive",
			"poll.Unused":    "stale entry",
		}
		usedAllow := map[string]bool{}
		errs := checkPollPackageMakeBoundaryPkg(&cp, allow, usedAllow)
		if len(errs) != 2 {
			t.Errorf("expected 2 errors for raw slice/sized-map make, got %d: %v", len(errs), errs)
		}
		if !usedAllow["poll.MakeSlice"] {
			t.Error("expected poll.MakeSlice allowlist entry to be marked used")
		}
		if usedAllow["poll.Unused"] {
			t.Error("expected poll.Unused allowlist entry to remain unused")
		}
	})
}

func TestBoundedFmtStringArgsUnit(t *testing.T) {
	t.Parallel()

	t.Run("unbounded_string_args_fail", func(t *testing.T) {
		cp, dirs := newUnitCheckedPkg(t, modulePath+"/internal/testpkg", `package testpkg
import (
	"fmt"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)
func f(s string, w wtf8.String, buf []byte) {
	_ = fmt.Sprintf("bad: %s", s)
	_ = fmt.Errorf("bad: %q", w)
	_ = fmt.Appendf(buf, "bad: %s", s)
}
`)
		errs := checkBoundedFmtStringArgsPkg(&cp, dirs)
		if len(errs) != 3 {
			t.Errorf("expected 3 errors for unbounded fmt string args, got %d: %v", len(errs), errs)
		}
	})

	t.Run("bounded_display_const_and_annotated_pass", func(t *testing.T) {
		cp, dirs := newUnitCheckedPkg(t, modulePath+"/internal/testpkg", `package testpkg
import (
	"fmt"
	"strconv"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)
func f(s string, w wtf8.String, ch wtf8.Chunk, n int) {
	_ = fmt.Sprintf("n=%d", n)
	_ = fmt.Sprintf("ok=%s", "const")
	_ = fmt.Errorf("ok=%s", wtf8.DisplayUTF8(w))
	_ = fmt.Sprintf("ok=%s", ch)
	_ = fmt.Sprintf("ok=%s", strconv.Itoa(n))
	if len(s) <= 32 {
		_ = fmt.Errorf("small=%s", s)
	}
	//ekuma:bounded-alloc bounded diagnostic
	_ = fmt.Sprintf("ann=%s", s)
	//ekuma:bounded-stdlib bounded diagnostic
	_ = fmt.Errorf("ann=%s", s)
	//ekuma:bounded-alloc stale directive on constant arg
	_ = fmt.Sprintf("const=%s", "ok")
}
`)
		errs := checkBoundedFmtStringArgsPkg(&cp, dirs)
		if len(errs) != 0 {
			t.Errorf("expected 0 errors, got %v", errs)
		}
		unused := 0
		for _, d := range dirs.byKind[dirBoundedAlloc] {
			if !d.used {
				unused++
			}
		}
		if unused != 1 {
			t.Errorf("expected 1 stale bounded-alloc directive, got %d", unused)
		}
	})
}

func TestBoundedStringConcatUnit(t *testing.T) {
	t.Parallel()

	t.Run("unbounded_concat_fails_once_per_chain", func(t *testing.T) {
		cp, dirs := newUnitCheckedPkg(t, modulePath+"/internal/testpkg", `package testpkg
import "github.com/hajimehoshi/ekuma/internal/wtf8"
func f(a, b string, w wtf8.String) (string, wtf8.String) {
	x := "prefix: " + a + " / " + b
	y := "get " + w
	return x, y
}
`)
		errs := checkBoundedStringConcatPkg(&cp, dirs)
		if len(errs) != 2 {
			t.Errorf("expected 2 errors (one per concat chain), got %d: %v", len(errs), errs)
		}
	})

	t.Run("bounded_operands_and_annotated_pass_and_stale_detected", func(t *testing.T) {
		cp, dirs := newUnitCheckedPkg(t, modulePath+"/internal/testpkg", `package testpkg
import (
	"strconv"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)
func f(s string, w wtf8.String, ch wtf8.Chunk, n int, r rune) string {
	_ = "a" + "b"
	_ = "val=" + wtf8.DisplayUTF8(w)
	_ = "n=" + strconv.Itoa(n)
	_ = "q=" + strconv.QuoteRune(r)
	_ = "ch=" + string(ch)
	_ = "r=" + string(r)
	if len(s) <= 16 {
		_ = "small=" + s
	}
	//ekuma:bounded-alloc bounded short identifier
	out := "id=" + s
	//ekuma:bounded-alloc stale directive on bounded concat
	_ = "n=" + strconv.Itoa(n)
	return out
}
`)
		errs := checkBoundedStringConcatPkg(&cp, dirs)
		if len(errs) != 0 {
			t.Errorf("expected 0 errors, got %v", errs)
		}
		unused := 0
		for _, d := range dirs.byKind[dirBoundedAlloc] {
			if !d.used {
				unused++
			}
		}
		if unused != 1 {
			t.Errorf("expected 1 stale bounded-alloc directive, got %d", unused)
		}
	})
}

func TestBoundedStringKeyMapOpsUnit(t *testing.T) {
	t.Parallel()

	t.Run("unbounded_string_map_ops_fail", func(t *testing.T) {
		cp, dirs := newUnitCheckedPkg(t, modulePath+"/internal/testpkg", `package testpkg
import "github.com/hajimehoshi/ekuma/internal/wtf8"
func f(m map[string]int, wm map[wtf8.String]int, k string, wk wtf8.String) int {
	m[k] = 1
	delete(m, k)
	_ = wm[wk]
	return m[k]
}
`)
		errs := checkBoundedOpsPkg(&cp, dirs, nil, bulkCheckStringMap)
		if len(errs) != 4 {
			t.Errorf("expected 4 errors for unbounded string-keyed map ops, got %d: %v", len(errs), errs)
		}
	})

	t.Run("const_guarded_and_annotated_pass", func(t *testing.T) {
		cp, dirs := newUnitCheckedPkg(t, modulePath+"/internal/testpkg", `package testpkg
func f(m map[string]int, im map[int]int, k string) int {
	_ = im[42]
	_ = m["const"]
	delete(m, "const")
	if len(k) <= 64 {
		m[k] = 1
		delete(m, k)
		_ = m[k]
	}
	//ekuma:bounded-stdlib bounded short key
	return m[k]
}
`)
		errs := checkBoundedOpsPkg(&cp, dirs, nil, bulkCheckStringMap)
		if len(errs) != 0 {
			t.Errorf("expected 0 errors, got %v", errs)
		}
	})
}

func TestBoundedStringComparisonsUnit(t *testing.T) {
	t.Parallel()

	t.Run("unbounded_string_comparisons_fail", func(t *testing.T) {
		cp, dirs := newUnitCheckedPkg(t, modulePath+"/internal/testpkg", `package testpkg
import "github.com/hajimehoshi/ekuma/internal/wtf8"
func f(a, b string, x, y wtf8.String) bool {
	if a == b {
		return true
	}
	return x != y
}
`)
		errs := checkBoundedOpsPkg(&cp, dirs, nil, bulkCheckStringCmp)
		if len(errs) != 2 {
			t.Errorf("expected 2 errors for unbounded string comparisons, got %d: %v", len(errs), errs)
		}
	})

	t.Run("const_guarded_and_annotated_pass", func(t *testing.T) {
		cp, dirs := newUnitCheckedPkg(t, modulePath+"/internal/testpkg", `package testpkg
func f(a, b string, n, m int) bool {
	if n == m || a == "const" || b != "" {
		return true
	}
	if len(a) <= 64 {
		if a == b {
			return true
		}
	}
	//ekuma:bounded-stdlib bounded short identifiers
	return a == b
}
`)
		errs := checkBoundedOpsPkg(&cp, dirs, nil, bulkCheckStringCmp)
		if len(errs) != 0 {
			t.Errorf("expected 0 errors, got %v", errs)
		}
	})
}

func TestBoundedBigIntAndSeqStdlibCallsUnit(t *testing.T) {
	t.Parallel()

	cp, dirs := newUnitCheckedPkg(t, modulePath+"/internal/testpkg", `package testpkg
import (
	"bytes"
	"math/big"
	"strings"
)
func f(x, y *big.Int, words []big.Word, s string, b []byte) {
	_ = x.Cmp(y)
	_ = x.CmpAbs(y)
	_ = x.SetBits(words)
	_ = x.TrailingZeroBits()
	for range strings.SplitSeq(s, "-") {}
	for range strings.SplitAfterSeq(s, "-") {}
	for range strings.FieldsSeq(s) {}
	for range strings.FieldsFuncSeq(s, func(r rune) bool { return r == ' ' }) {}
	for range strings.Lines(s) {}
	_ = bytes.SplitAfter(b, []byte("-"))
	_ = bytes.SplitAfterN(b, []byte("-"), 2)
	for range bytes.SplitSeq(b, []byte("-")) {}
	for range bytes.SplitAfterSeq(b, []byte("-")) {}
	for range bytes.FieldsSeq(b) {}
	for range bytes.FieldsFuncSeq(b, func(r rune) bool { return r == ' ' }) {}
	for range bytes.Lines(b) {}
}
`)
	errs := checkBoundedBulkStdlibCallsPkg(&cp, dirs, nil)
	if len(errs) != 16 {
		t.Errorf("expected 16 errors for unannotated big.Int and Seq/SplitAfter calls, got %d: %v", len(errs), errs)
	}
}

// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

// isBoundedSpanType reports whether t is poll.Span[T] or wtf8.Chunk.
func isBoundedSpanType(t types.Type) bool {
	if t == nil {
		return false
	}
	nt, ok := types.Unalias(t).(*types.Named)
	if !ok || nt.Obj() == nil || nt.Obj().Pkg() == nil {
		return false
	}
	pkg := nt.Obj().Pkg().Path()
	name := nt.Obj().Name()
	return (pkg == modulePath+"/internal/poll" && name == "Span") ||
		(pkg == modulePath+"/internal/wtf8" && name == "Chunk")
}

// isDebugOrValidateFunc reports whether fn is a validation-only or diagnostic disassembler helper.
func isDebugOrValidateFunc(p *checkedPackage, file *ast.File, fn *ast.FuncDecl) bool {
	filename := p.fset.Position(file.Pos()).Filename
	if p.isValidationFile(file) || strings.HasSuffix(filename, "_validate.go") {
		return true
	}
	owner := shortOwner(p, fn)
	if strings.HasPrefix(owner, "bytecode.validate") ||
		strings.HasPrefix(owner, "bytecode.validator.") ||
		strings.HasPrefix(owner, "bytecode.validationError.") ||
		strings.HasPrefix(owner, "bytecode.disassemble") ||
		strings.HasPrefix(owner, "bytecode.disassembler.") ||
		owner == "bytecode.appendEscaped" ||
		owner == "wtf8.isCanonical" {
		return true
	}
	return false
}

// compositeLitLen returns the static element count of a slice, array, or map composite literal,
// or string literal length, if it can be determined statically.
func compositeLitLen(p *checkedPackage, expr ast.Expr) (int64, bool) {
	if expr == nil {
		return 0, false
	}
	expr = ast.Unparen(expr)
	if tv, ok := p.info.Types[expr]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
		return int64(len(constant.StringVal(tv.Value))), true
	}
	lit, ok := expr.(*ast.CompositeLit)
	if !ok {
		return 0, false
	}
	t := p.info.TypeOf(lit)
	if t == nil {
		return 0, false
	}
	switch u := t.Underlying().(type) {
	case *types.Array:
		return u.Len(), true
	case *types.Slice, *types.Map:
		return int64(len(lit.Elts)), true
	}
	return 0, false
}

// collectReadOnlyPkgTables returns package-level variables in p initialized from a composite
// or string literal that are never mutated or address-taken anywhere in p, mapped to their
// static element or byte count.
func collectReadOnlyPkgTables(p *checkedPackage) map[*types.Var]int64 {
	candidates := map[*types.Var]int64{}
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
					if !ok || v.Exported() {
						continue
					}
					if n, ok := compositeLitLen(p, vs.Values[i]); ok {
						candidates[v] = n
					}
				}
			}
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	var rootVar func(expr ast.Expr) *types.Var
	rootVar = func(expr ast.Expr) *types.Var {
		switch e := ast.Unparen(expr).(type) {
		case *ast.Ident:
			v, _ := p.info.Uses[e].(*types.Var)
			return v
		case *ast.IndexExpr:
			return rootVar(e.X)
		case *ast.SliceExpr:
			return rootVar(e.X)
		case *ast.SelectorExpr:
			return rootVar(e.X)
		}
		return nil
	}

	for _, file := range p.files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch s := n.(type) {
				case *ast.AssignStmt:
					for _, lhs := range s.Lhs {
						if v := rootVar(lhs); v != nil {
							delete(candidates, v)
						}
					}
				case *ast.IncDecStmt:
					if v := rootVar(s.X); v != nil {
						delete(candidates, v)
					}
				case *ast.UnaryExpr:
					if s.Op == token.AND {
						if v := rootVar(s.X); v != nil {
							delete(candidates, v)
						}
					}
				case *ast.CallExpr:
					if id, ok := ast.Unparen(s.Fun).(*ast.Ident); ok {
						if bi, ok := p.info.Uses[id].(*types.Builtin); ok {
							switch bi.Name() {
							case "delete", "clear":
								if len(s.Args) > 0 {
									if v := rootVar(s.Args[0]); v != nil {
										delete(candidates, v)
									}
								}
							case "copy":
								if len(s.Args) > 0 {
									if v := rootVar(s.Args[0]); v != nil {
										delete(candidates, v)
									}
								}
							}
						}
					}
				}
				return true
			})
		}
	}
	return candidates
}

// isSyncOnceCall reports whether call is sync.(*Once).Do, sync.OnceFunc, sync.OnceValue, or sync.OnceValues.
func isSyncOnceCall(p *checkedPackage, call *ast.CallExpr) bool {
	var id *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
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
	fn, ok := used(p.info.Uses[id]).(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Pkg().Path() != "sync" {
		return false
	}
	if recv := fn.Signature().Recv(); recv != nil {
		nt := namedType(recv.Type())
		return nt != nil && nt.Obj().Name() == "Once" && fn.Name() == "Do"
	}
	switch fn.Name() {
	case "OnceFunc", "OnceValue", "OnceValues":
		return true
	}
	return false
}

// collectOnceOnlyFuncs returns unexported functions in p that are only referenced from init
// functions, package-level var initializers, or sync.Once* calls within the same file
// (preventing platform-specific callers in other files from changing a file's status across GOOS).
func collectOnceOnlyFuncs(p *checkedPackage) map[*types.Func]bool {
	unexported := map[*types.Func]bool{}
	funcFile := map[*types.Func]*ast.File{}
	for _, file := range p.files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || fn.Name.Name == "init" {
				continue
			}
			fobj, ok := p.info.Defs[fn.Name].(*types.Func)
			if !ok || fobj.Exported() {
				continue
			}
			unexported[fobj] = true
			funcFile[fobj] = file
		}
	}
	if len(unexported) == 0 {
		return nil
	}

	referencedOutsideOnce := map[*types.Func]bool{}
	referencedInOnce := map[*types.Func]bool{}
	callers := map[*types.Func][]*types.Func{}

	markRefs := func(curFile *ast.File, root ast.Node, inOnce bool, caller *types.Func) {
		var walk func(n ast.Node, onceCtx bool)
		walk = func(n ast.Node, onceCtx bool) {
			if n == nil {
				return
			}
			ast.Inspect(n, func(cur ast.Node) bool {
				if call, ok := cur.(*ast.CallExpr); ok && isSyncOnceCall(p, call) {
					for _, arg := range call.Args {
						walk(arg, true)
					}
					return false
				}
				if id, ok := cur.(*ast.Ident); ok {
					if fobj, ok := used(p.info.Uses[id]).(*types.Func); ok && unexported[fobj] {
						if onceCtx && funcFile[fobj] == curFile {
							referencedInOnce[fobj] = true
						} else if caller != nil && unexported[caller] && funcFile[fobj] == curFile {
							callers[fobj] = append(callers[fobj], caller)
						} else {
							referencedOutsideOnce[fobj] = true
						}
					}
				}
				return true
			})
		}
		walk(root, inOnce)
	}

	for _, file := range p.files {
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if vs, ok := spec.(*ast.ValueSpec); ok {
						for _, val := range vs.Values {
							markRefs(file, val, false, nil)
						}
					}
				}
			case *ast.FuncDecl:
				if d.Body == nil {
					continue
				}
				if d.Name.Name == "init" {
					markRefs(file, d.Body, true, nil)
					continue
				}
				fobj, _ := p.info.Defs[d.Name].(*types.Func)
				markRefs(file, d.Body, false, fobj)
			}
		}
	}

	// Propagate referencedOutsideOnce transitively along callers.
	changed := true
	for changed {
		changed = false
		for fn, cs := range callers {
			if referencedOutsideOnce[fn] {
				continue
			}
			for _, c := range cs {
				if referencedOutsideOnce[c] || !referencedInOnce[c] {
					if referencedOutsideOnce[c] {
						referencedOutsideOnce[fn] = true
						changed = true
						break
					}
				}
			}
		}
	}

	// Any unexported function referenced in once (or only by once-only functions) and never outside.
	result := map[*types.Func]bool{}
	for fn := range unexported {
		if referencedInOnce[fn] && !referencedOutsideOnce[fn] {
			result[fn] = true
		}
	}
	changed = true
	for changed {
		changed = false
		for fn, cs := range callers {
			if result[fn] || referencedOutsideOnce[fn] || len(cs) == 0 {
				continue
			}
			allOnce := true
			for _, c := range cs {
				if !result[c] {
					allOnce = false
					break
				}
			}
			if allOnce {
				result[fn] = true
				changed = true
			}
		}
	}
	return result
}

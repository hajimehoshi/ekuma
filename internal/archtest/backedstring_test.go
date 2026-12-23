// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"
)

// backedStringStrAllow lists leaf functions in internal/intl/* and internal/builtin/intl that are
// audited to read wtf8.BackedString.Str directly outside len/comparison/WriteString contexts.
var backedStringStrAllow = map[string]string{
	"intl/duration.Formatter.formatNumeric":            "formats bounded float64 duration components",
	"intl/duration.withUnit":                           "copies bounded float64 duration parts",
	"intl/number.Decimal.plain":                        "leaf decimal string formatter",
	"intl/number.Digits.FormatToString":                "returns formatted string for internal plural selection",
	"intl/number.Digits.formatToString":                "leaf rounding formatter re-wrapping via Sub",
	"intl/number.Formatter.FormatRangeToStringLimited": "string-returning wrapper around FormatRangeToStringBacked",
	"intl/number.Formatter.FormatToStringLimited":      "string-returning wrapper around FormatToStringBacked",
	"intl/number.Formatter.currencySpacing":            "inspects boundary runes only",
	"intl/number.Formatter.digitParts":                 "splits digits and re-wraps via BackedString.Sub",
	"intl/number.Formatter.format":                     "records compactString for internal plural selection",
	"intl/number.FromIntegerBacked":                    "strips optional minus sign and re-wraps via BackedString.Sub",
	"intl/number.ParseBacked":                          "parses digits and re-wraps via BackedString.Sub",
	"intl/number.PluralFormatter.FormatWithIdentity":   "returns formatted string for internal plural selection",
	"intl/number.Transliterate":                        "string-returning wrapper around transliterateBacked",
	"intl/number.codePoints":                           "counts non-bidi runes only",
	"intl/number.mergeLiterals":                        "concatenates adjacent literal parts into OwnedBackedString",
	"intl/number.mergeRangeLiterals":                   "concatenates adjacent literal range parts into OwnedBackedString",
	"intl/number.newDecimal":                           "trims zeros and re-wraps via BackedString.Sub",
	"intl/number.partsEqual":                           "compares part text without retaining substrings",
	"intl/number.partsString":                          "internal string wrapper for plural selection",
	"intl/number.roundTo":                              "rounds digits and re-wraps via BackedString.Sub",
	"intl/number.toRawFixed":                           "formats fixed digits and re-wraps via BackedString.Sub",
	"intl/number.toRawPrecision":                       "formats precision digits and re-wraps via BackedString.Sub",
}

// builderStringCtorAllow lists functions audited to pass strings.Builder.String() or
// wtf8.Builder.String() directly into a raw string constructor because the builder is tiny and
// statically bounded.
var builderStringCtorAllow = map[string]string{
	"runtime/internal/heap.RealmPart.NewStringBuilder": "capacity-aware string builder constructor itself",
}

// TestBackedStringBoundary enforces BackedString usage across string-construction and Intl
// boundaries, prevents builder backing-capacity loss, and verifies that sliceText downcasts stay
// removed from heap.
func TestBackedStringBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var (
			backedStringType     types.Type
			backedStrField       *types.Var
			wtf8StringObj        types.Object
			wtf8FromASCIIObj     types.Object
			ownedBackedStringObj types.Object
			wtf8BuilderOwnString types.Object
			wtf8BuilderString    types.Object
			stdBuilderString     types.Object
			rawConstructors      = map[types.Object]string{}
		)
		for _, p := range prog.pkgs {
			switch p.path {
			case modulePath + "/internal/wtf8":
				for _, imp := range p.pkg.Imports() {
					if imp.Path() == "strings" {
						if tn, ok := imp.Scope().Lookup("Builder").(*types.TypeName); ok {
							ptr := types.NewPointer(tn.Type())
							if obj, _, _ := types.LookupFieldOrMethod(ptr, true, imp, "String"); obj != nil {
								stdBuilderString = used(obj)
							}
						}
					}
				}
				if tn, ok := p.pkg.Scope().Lookup("BackedString").(*types.TypeName); ok {
					backedStringType = tn.Type()
					if st, ok := tn.Type().Underlying().(*types.Struct); ok {
						for f := range st.Fields() {
							if f.Name() == "Str" {
								backedStrField = f
							}
						}
					}
				}
				wtf8StringObj = p.pkg.Scope().Lookup("String")
				wtf8FromASCIIObj = p.pkg.Scope().Lookup("FromASCII")
				ownedBackedStringObj = p.pkg.Scope().Lookup("OwnedBackedString")
				if tn, ok := p.pkg.Scope().Lookup("Builder").(*types.TypeName); ok {
					ptr := types.NewPointer(tn.Type())
					if obj, _, _ := types.LookupFieldOrMethod(ptr, true, p.pkg, "OwnString"); obj != nil {
						wtf8BuilderOwnString = used(obj)
					}
					if obj, _, _ := types.LookupFieldOrMethod(ptr, true, p.pkg, "String"); obj != nil {
						wtf8BuilderString = used(obj)
					}
				}
			case modulePath + "/internal/runtime/internal/heap":
				for _, forbidden := range []string{"sliceText", "nonASCIISliceText", "pinnedSliceText"} {
					if p.pkg.Scope().Lookup(forbidden) != nil {
						t.Errorf("internal/runtime/internal/heap must not declare %s; store backingLen in stringMeta", forbidden)
					}
				}
				if fn := p.pkg.Scope().Lookup("RealmNewString"); fn != nil {
					rawConstructors[used(fn)] = "heap.RealmNewString"
				}
				if fn := p.pkg.Scope().Lookup("RealmNewASCIIString"); fn != nil {
					rawConstructors[used(fn)] = "heap.RealmNewASCIIString"
				}
				if tn, ok := p.pkg.Scope().Lookup("RealmPart").(*types.TypeName); ok {
					ptr := types.NewPointer(tn.Type())
					for _, name := range []string{"NewString", "NewStringUnpolled"} {
						if obj, _, _ := types.LookupFieldOrMethod(ptr, true, p.pkg, name); obj != nil {
							rawConstructors[used(obj)] = "RealmPart." + name
						}
					}
				}
			case modulePath + "/internal/builtin/intl":
				if fn := p.pkg.Scope().Lookup("newString"); fn != nil {
					rawConstructors[used(fn)] = "builtin/intl.newString"
				}
			}
		}
		if backedStringType == nil || backedStrField == nil || wtf8StringObj == nil ||
			ownedBackedStringObj == nil || wtf8BuilderOwnString == nil || wtf8BuilderString == nil || stdBuilderString == nil {
			t.Fatalf("missing BackedString/Builder symbols: type=%v str=%v wtf8String=%v owned=%v ownStr=%v bStr=%v stdStr=%v",
				backedStringType, backedStrField, wtf8StringObj, ownedBackedStringObj, wtf8BuilderOwnString, wtf8BuilderString, stdBuilderString)
		}

		callTarget := func(p *checkedPackage, call *ast.CallExpr) types.Object {
			switch fun := ast.Unparen(call.Fun).(type) {
			case *ast.Ident:
				return used(p.info.Uses[fun])
			case *ast.SelectorExpr:
				return used(p.info.Uses[fun.Sel])
			}
			return nil
		}

		unwrapStringConv := func(p *checkedPackage, expr ast.Expr) ast.Expr {
			for {
				expr = unwrapWTF8Conversion(p, expr, wtf8StringObj)
				call, ok := expr.(*ast.CallExpr)
				if !ok || len(call.Args) != 1 {
					return expr
				}
				target := callTarget(p, call)
				if target != nil && (target == wtf8FromASCIIObj || target.Name() == "string" && target.Pkg() == nil) {
					expr = ast.Unparen(call.Args[0])
					continue
				}
				return expr
			}
		}

		isBackedStrSel := func(p *checkedPackage, expr ast.Expr) bool {
			expr = unwrapWTF8Conversion(p, expr, wtf8StringObj)
			sel, ok := expr.(*ast.SelectorExpr)
			if !ok {
				return false
			}
			return p.info.Uses[sel.Sel] == backedStrField
		}

		isBuilderStringExpr := func(p *checkedPackage, expr ast.Expr, builderVars map[types.Object]bool) bool {
			expr = unwrapStringConv(p, expr)
			if id, ok := expr.(*ast.Ident); ok && builderVars != nil {
				if obj := p.info.Uses[id]; obj != nil && builderVars[obj] {
					return true
				}
			}
			call, ok := expr.(*ast.CallExpr)
			if !ok {
				return false
			}
			target := callTarget(p, call)
			return target == stdBuilderString || target == wtf8BuilderString
		}

		usedAllow := map[string]bool{}
		usedBuilderCtorAllow := map[string]bool{}

		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			isIntl := strings.HasPrefix(p.path, modulePath+"/internal/intl/") || p.path == modulePath+"/internal/builtin/intl"
			for _, file := range p.files {
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					owner := shortOwner(&p, fn)
					builderVars := map[types.Object]bool{}
					var stack []ast.Node
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						if n == nil {
							stack = stack[:len(stack)-1]
							return false
						}
						var parent ast.Node
						if len(stack) > 0 {
							parent = stack[len(stack)-1]
						}
						stack = append(stack, n)

						switch node := n.(type) {
						case *ast.AssignStmt:
							if len(node.Rhs) == 1 {
								if call, ok := ast.Unparen(node.Rhs[0]).(*ast.CallExpr); ok && callTarget(&p, call) == wtf8BuilderOwnString {
									if len(node.Lhs) == 2 {
										if id, ok := ast.Unparen(node.Lhs[1]).(*ast.Ident); ok && id.Name == "_" {
											t.Errorf("%v: %s discards backingLen from Builder.OwnString; use BackedString or pass backingLen to NewStringBacked",
												p.fset.Position(node.Pos()), owner)
										}
									}
								}
								if len(node.Lhs) == 1 && isBuilderStringExpr(&p, node.Rhs[0], builderVars) {
									if id, ok := ast.Unparen(node.Lhs[0]).(*ast.Ident); ok && id.Name != "_" {
										if obj := p.info.Defs[id]; obj != nil {
											builderVars[obj] = true
										} else if obj := p.info.Uses[id]; obj != nil {
											builderVars[obj] = true
										}
									}
								}
							}
						case *ast.ExprStmt:
							if call, ok := ast.Unparen(node.X).(*ast.CallExpr); ok && callTarget(&p, call) == wtf8BuilderOwnString {
								t.Errorf("%v: %s discards results of Builder.OwnString",
									p.fset.Position(node.Pos()), owner)
							}
						case *ast.CallExpr:
							callee := callTarget(&p, node)
							if callee == ownedBackedStringObj && len(node.Args) == 1 && isBuilderStringExpr(&p, node.Args[0], builderVars) {
								t.Errorf("%v: %s passes builder.String() to wtf8.OwnedBackedString; use wtf8.FromBuilder or Builder.BackedString instead",
									p.fset.Position(node.Pos()), owner)
							}
							if name, ok := rawConstructors[callee]; ok {
								for _, arg := range node.Args {
									if isBackedStrSel(&p, arg) {
										t.Errorf("%v: %s passes BackedString.Str to %s; use NewBackedString instead",
											p.fset.Position(node.Pos()), owner, name)
									}
									if isBuilderStringExpr(&p, arg, builderVars) {
										if builderStringCtorAllow[owner] != "" {
											usedBuilderCtorAllow[owner] = true
										} else {
											t.Errorf("%v: %s passes builder.String() directly to %s; use NewStringBuilder, NewBuilderString, or NewBackedString instead",
												p.fset.Position(node.Pos()), owner, name)
										}
									}
								}
							}
						case *ast.SelectorExpr:
							if isIntl && p.info.Uses[node.Sel] == backedStrField {
								if isSafeBackedStrParent(&p, parent, node) {
									return true
								}
								if backedStringStrAllow[owner] != "" {
									usedAllow[owner] = true
								} else {
									t.Errorf("%v: %s strips BackedString.Str directly; pass BackedString or audit in backedStringStrAllow",
										p.fset.Position(node.Pos()), owner)
								}
							}
						}
						return true
					})
				}
			}
		}

		for _, name := range slices.Sorted(maps.Keys(backedStringStrAllow)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no backedStringStrAllow entry", name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(builderStringCtorAllow)) {
			if !usedBuilderCtorAllow[name] {
				t.Errorf("%s needs no builderStringCtorAllow entry", name)
			}
		}
	})
}

func isSafeBackedStrParent(p *checkedPackage, parent ast.Node, sel *ast.SelectorExpr) bool {
	switch par := parent.(type) {
	case *ast.CallExpr:
		switch fun := ast.Unparen(par.Fun).(type) {
		case *ast.Ident:
			if fun.Name == "len" || fun.Name == "writeStringChunked" {
				return true
			}
		case *ast.SelectorExpr:
			if fun.Sel.Name == "WriteString" {
				return true
			}
		}
	case *ast.BinaryExpr:
		if par.Op == token.EQL || par.Op == token.NEQ {
			return true
		}
	}
	return false
}

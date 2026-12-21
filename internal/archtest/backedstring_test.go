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
	"intl/duration.Formatter.formatNumeric":          "formats bounded float64 duration components",
	"intl/duration.withUnit":                         "copies bounded float64 duration parts",
	"intl/number.Decimal.plain":                      "leaf decimal string formatter",
	"intl/number.Digits.FormatToString":              "returns formatted string for internal plural selection",
	"intl/number.Digits.formatToString":              "leaf rounding formatter re-wrapping via Sub",
	"intl/number.Formatter.currencySpacing":          "inspects boundary runes only",
	"intl/number.Formatter.digitParts":               "splits digits and re-wraps via BackedString.Sub",
	"intl/number.Formatter.format":                   "records compactString for internal plural selection",
	"intl/number.ParseBacked":                        "parses digits and re-wraps via BackedString.Sub",
	"intl/number.PluralFormatter.FormatWithIdentity": "returns formatted string for internal plural selection",
	"intl/number.codePoints":                         "counts non-bidi runes only",
	"intl/number.mergeLiterals":                      "concatenates adjacent literal parts into OwnedBackedString",
	"intl/number.mergeRangeLiterals":                 "concatenates adjacent literal range parts into OwnedBackedString",
	"intl/number.newDecimal":                         "trims zeros and re-wraps via BackedString.Sub",
	"intl/number.partsEqual":                         "compares part text without retaining substrings",
	"intl/number.roundTo":                            "rounds digits and re-wraps via BackedString.Sub",
	"intl/number.toRawFixed":                         "formats fixed digits and re-wraps via BackedString.Sub",
	"intl/number.toRawPrecision":                     "formats precision digits and re-wraps via BackedString.Sub",
}

// TestBackedStringBoundary enforces BackedString usage across string-construction and Intl
// boundaries, and verifies that sliceText downcasts stay removed from heap.
func TestBackedStringBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var (
			backedStringType types.Type
			backedStrField   *types.Var
			wtf8StringObj    types.Object
			rawConstructors  = map[types.Object]string{}
		)
		for _, p := range prog.pkgs {
			switch p.path {
			case modulePath + "/internal/wtf8":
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
		if backedStringType == nil || backedStrField == nil || wtf8StringObj == nil {
			t.Fatalf("missing wtf8.BackedString symbols: type=%v str=%v wtf8String=%v", backedStringType, backedStrField, wtf8StringObj)
		}

		isBackedStrSel := func(p *checkedPackage, expr ast.Expr) bool {
			expr = unwrapWTF8Conversion(p, expr, wtf8StringObj)
			sel, ok := expr.(*ast.SelectorExpr)
			if !ok {
				return false
			}
			return p.info.Uses[sel.Sel] == backedStrField
		}

		usedAllow := map[string]bool{}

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
						case *ast.CallExpr:
							var callee types.Object
							switch fun := ast.Unparen(node.Fun).(type) {
							case *ast.Ident:
								callee = used(p.info.Uses[fun])
							case *ast.SelectorExpr:
								callee = used(p.info.Uses[fun.Sel])
							}
							if name, ok := rawConstructors[callee]; ok {
								for _, arg := range node.Args {
									if isBackedStrSel(&p, arg) {
										t.Errorf("%v: %s passes BackedString.Str to %s; use NewBackedString instead",
											p.fset.Position(node.Pos()), owner, name)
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

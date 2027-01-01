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

// backedStringStrAllow lists functions audited to read wtf8.BackedString.Str directly outside
// len/comparison/WriteString contexts.
var backedStringStrAllow = map[string]string{
	"builtin.formatDateString":                                "repaired timezone name is copied into formatted date string and not retained",
	"builtin.regExpReplace":                                   "replacement text from LimitedBuilder.BackedString is copied into outer LimitedBuilder",
	"builtin/intl.displayNamesData.of":                        "reads calendar code for lookup; passes BackedString to newBackedString",
	"builtin/intl.newLocale":                                  "parses variants and keywords re-serialized by newLocaleData",
	"builtin/intl.subtagOption":                               "validates bounded BCP 47 subtag option",
	"builtin/intl.typeOption":                                 "validates calendar or numberingSystem option for CLDR lookup",
	"compiler.compiler.attachSource":                          "slices or clones source text bounded by script source budget",
	"intl/duration.Formatter.formatNumeric":                   "formats bounded float64 duration components",
	"intl/duration.withUnit":                                  "copies bounded float64 duration parts",
	"intl/number.Decimal.plain":                               "leaf decimal string formatter",
	"intl/number.Digits.FormatToString":                       "returns formatted string for internal plural selection",
	"intl/number.Digits.formatToString":                       "leaf rounding formatter re-wrapping via Sub",
	"intl/number.Formatter.FormatRangeToStringLimited":        "string-returning wrapper around FormatRangeToStringBacked",
	"intl/number.Formatter.FormatToStringLimited":             "string-returning wrapper around FormatToStringBacked",
	"intl/number.Formatter.currencySpacing":                   "inspects boundary runes only",
	"intl/number.Formatter.digitParts":                        "splits digits and re-wraps via BackedString.Sub",
	"intl/number.Formatter.format":                            "records compactString for internal plural selection",
	"intl/number.FromIntegerBacked":                           "strips optional minus sign and re-wraps via BackedString.Sub",
	"intl/number.ParseBacked":                                 "parses digits and re-wraps via BackedString.Sub",
	"intl/number.PluralFormatter.FormatWithIdentity":          "returns formatted string for internal plural selection",
	"intl/number.Transliterate":                               "string-returning wrapper around transliterateBacked",
	"intl/number.codePoints":                                  "counts non-bidi runes only",
	"intl/number.concatLeadingZeros":                          "small fast path (<= scanStep) allocates exact string",
	"intl/number.concatZeros":                                 "small fast path (<= scanStep) allocates exact string",
	"intl/number.mergeLiterals":                               "concatenates adjacent literal parts into OwnedBackedString",
	"intl/number.mergeRangeLiterals":                          "concatenates adjacent literal range parts into OwnedBackedString",
	"intl/number.newDecimal":                                  "trims zeros and re-wraps via BackedString.Sub",
	"intl/number.partsEqual":                                  "compares part text without retaining substrings",
	"intl/number.partsString":                                 "internal string wrapper for plural selection",
	"intl/number.roundTo":                                     "rounds digits and re-wraps via BackedString.Slice",
	"intl/number.toRawFixed":                                  "formats fixed digits and re-wraps via BackedString.Sub",
	"intl/number.toRawPrecision":                              "formats precision digits and re-wraps via BackedString.Sub",
	"numconv.FormatBigInt":                                    "string-returning wrapper around FormatBigIntBacked",
	"runtime/engine.ExecutionContext.AffixString":             "string-returning helper for small error/format affixes",
	"runtime/engine.ExecutionContext.BigIntToString":          "string-returning wrapper around BigIntToStringBacked",
	"runtime/engine.ExecutionContext.CreateDynamicFunction":   "joined parameter list from LimitedBuilder.BackedString is parsed and not retained as a JS string",
	"runtime/engine.ExecutionContext.HostString":              "clones small strings <= MinDetachBackingBytes before wrapping",
	"runtime/engine.ExecutionContext.HostStringUnpolled":      "clones small strings <= MinDetachBackingBytes before wrapping",
	"runtime/engine.ExecutionContext.compileEval":             "extracts eval source text slice",
	"runtime/engine.ExecutionContext.HostPropKey":             "interns the text, which copies it",
	"runtime/engine.ExecutionContext.newErrorBacked":          "clips and repairs error message, passing BackedString to NewBackedString and newErrorData",
	"runtime/engine.HostWTF8Unpolled":                         "string-returning wrapper around hostWTF8BackedUnpolled",
	"runtime/engine.repairSourceUTF8":                         "clones repaired source when !bs.IsDetached()",
	"runtime/engine.throwSite.location":                       "extracts single bounded source line for exception reporting",
	"runtime/internal/heap.Error.Error":                       "clones error stack string for Go error interface",
	"runtime/internal/heap.RealmPart.NewBackedString":         "BackedString-to-Value constructor itself",
	"runtime/internal/heap.RealmPart.NewBackedStringUnpolled": "poll-free BackedString-to-Value constructor itself",
	"unorm.StringLimited":                                     "string-returning wrapper around StringLimitedBacked",
	"wtf8.BackedString.Slice":                                 "BackedString.Slice implementation itself",
	"wtf8.FromValidUTF8":                                      "string-returning wrapper around FromValidUTF8Backed",
	"wtf8.FromValidUTF8BackedString":                          "BackedString UTF-8 repair helper itself",
	"wtf8.MapWellFormedLimited":                               "copies mapped chunk into Builder",
	"wtf8.WriteBackedString":                                  "copies BackedString chunks into Builder",
	"xstrings.ToLowerCase":                                    "string-returning wrapper around mapCase",
	"xstrings.ToUpperCase":                                    "string-returning wrapper around mapCase",
}

// builderStringCtorAllow lists functions audited to pass strings.Builder.String() or
// wtf8.Builder.String() directly into a raw string constructor because the builder is tiny and
// statically bounded.
var builderStringCtorAllow = map[string]string{}

// builderStringReturnAllow lists functions audited to return strings.Builder.String() or
// wtf8.Builder.String() directly instead of wtf8.BackedString.
var builderStringReturnAllow = map[string]string{
	"builtin.repeatString":                   "grows builder to exact total length",
	"builtin/intl.durationFormatData.format": "concatenates at most 10 bounded float64 duration units",
	"datetime.LocaleDateString":              "formats bounded date string",
	"datetime.formatWithTimeZone":            "pre-grows builder to exact total length",
	"intl/date.Formatter.FormatLocaleText":   "formats bounded date/time string",
	"intl/date.formatMessage":                "formats bounded CLDR date message pattern",
	"intl/date.pattern.String":               "formats bounded CLDR date pattern",
	"intl/date.quoteLiteral":                 "quotes bounded CLDR date pattern literal",
	"intl/date.skeleton.String":              "formats bounded CLDR date skeleton",
	"intl/date.skeleton.base":                "formats bounded CLDR date skeleton base",
	"intl/date.skeletonFor":                  "formats bounded CLDR date skeleton",
	"intl/date.splitSkeleton":                "splits bounded CLDR date skeleton",
	"intl/displaynames.joinQualifiers":       "pre-grows builder to exact joined qualifier length",
	"intl/displaynames.replacePair":          "formats bounded CLDR display name pattern",
	"intl/number.shiftPointForPlural":        "transient shifted decimal string for internal plural selection",
	"localetag.LanguageID.String":            "pre-grows builder to exact serialized length",
	"localetag.Tag.String":                   "pre-grows builder to exact serialized length",
	"localetag.lower":                        "pre-grows builder to exact input length",
	"parser.parser.cloneBytes":               "copies decoded literal buffer to exact-sized string",
	"parser.parser.normalizeTemplateRaw":     "builds normalized template raw literal during parsing",
	"parser.parser.scanIdentName":            "builds escaped identifier name during parsing",
	"parser.parser.stripUnderscores":         "strips numeric separator underscores during parsing",
	"poll.StringBuilder.String":              "StringBuilder.String method itself",
	"wtf8.Buffer.String":                     "Buffer.String method itself",
	"wtf8.Builder.OwnString":                 "Builder.OwnString method itself",
	"wtf8.Builder.String":                    "Builder.String method itself",
	"wtf8.Slice":                             "pre-grows builder to exact output length",
	"wtf8.replaceSurrogates":                 "builds Go UTF-8 display/cloned string",
}

// fromValidUTF8Allow lists functions audited to call wtf8.FromValidUTF8 instead of
// wtf8.FromValidUTF8Backed.
var fromValidUTF8Allow = map[string]string{
	"datetime.scanner.parseFormatted":                 "compares zone label without retaining result",
	"runtime/engine.ExecutionContext.propertyKeyList": "converts int64 index (<= 20 bytes) to property key",
	"runtime/internal/heap.writeLocation":             "writes frame prefix into errorStackBuilder without retaining",
	"runtime/quiet.DateToStringKernel":                "converts bounded stack-formatted date string",
}

// bigIntToStringAllow lists functions audited to call ExecutionContext.BigIntToString instead of
// ExecutionContext.BigIntToStringBacked.
var bigIntToStringAllow = map[string]string{
	"runtime/engine.ExecutionContext.ToString": "string-returning abstract operation; value-returning callers use toStringValue",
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
			wtf8FromValidUTF8Obj types.Object
			ownedBackedStringObj types.Object
			wtf8BuilderOwnString types.Object
			wtf8BuilderString    types.Object
			stdBuilderString     types.Object
			pollBuilderString    types.Object
			bigIntToStringObj    types.Object
			rawConstructors      = map[types.Object]string{}
		)
		for _, p := range prog.pkgs {
			switch p.path {
			case modulePath + "/internal/poll":
				if tn, ok := p.pkg.Scope().Lookup("StringBuilder").(*types.TypeName); ok {
					ptr := types.NewPointer(tn.Type())
					if obj, _, _ := types.LookupFieldOrMethod(ptr, true, p.pkg, "String"); obj != nil {
						pollBuilderString = used(obj)
					}
				}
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
				wtf8FromValidUTF8Obj = p.pkg.Scope().Lookup("FromValidUTF8")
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
			case modulePath + "/internal/runtime/engine":
				if tn, ok := p.pkg.Scope().Lookup("ExecutionContext").(*types.TypeName); ok {
					ptr := types.NewPointer(tn.Type())
					if obj, _, _ := types.LookupFieldOrMethod(ptr, true, p.pkg, "BigIntToString"); obj != nil {
						bigIntToStringObj = used(obj)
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
			wtf8FromValidUTF8Obj == nil || ownedBackedStringObj == nil || wtf8BuilderOwnString == nil ||
			wtf8BuilderString == nil || stdBuilderString == nil || pollBuilderString == nil || bigIntToStringObj == nil {
			t.Fatalf("missing BackedString/Builder symbols: type=%v str=%v wtf8String=%v fromUTF8=%v owned=%v ownStr=%v bStr=%v stdStr=%v pollStr=%v bigInt=%v",
				backedStringType, backedStrField, wtf8StringObj, wtf8FromValidUTF8Obj, ownedBackedStringObj, wtf8BuilderOwnString, wtf8BuilderString, stdBuilderString, pollBuilderString, bigIntToStringObj)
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
			return target == stdBuilderString || target == pollBuilderString || target == wtf8BuilderString
		}

		usedAllow := map[string]bool{}
		usedBuilderCtorAllow := map[string]bool{}
		usedBuilderReturnAllow := map[string]bool{}
		usedFromValidUTF8Allow := map[string]bool{}
		usedBigIntToStringAllow := map[string]bool{}

		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			rel := strings.TrimPrefix(p.path, modulePath+"/")
			if rel == "cmd" || strings.HasPrefix(rel, "cmd/") || isTestOnlyPackage(p.path) {
				continue
			}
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
											t.Errorf("%v: %s discards backingLen from Builder.OwnString; use BackedString or pass backingLen to NewStringWithBacking",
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
						case *ast.ReturnStmt:
							for _, res := range node.Results {
								if isBuilderStringExpr(&p, res, builderVars) {
									if builderStringReturnAllow[owner] != "" {
										usedBuilderReturnAllow[owner] = true
									} else {
										t.Errorf("%v: %s returns builder.String() directly; return wtf8.BackedString via wtf8.FromBuilder or audit in builderStringReturnAllow",
											p.fset.Position(node.Pos()), owner)
									}
								}
							}
						case *ast.CallExpr:
							callee := callTarget(&p, node)
							if callee == wtf8FromValidUTF8Obj {
								if fromValidUTF8Allow[owner] != "" {
									usedFromValidUTF8Allow[owner] = true
								} else {
									t.Errorf("%v: %s calls wtf8.FromValidUTF8; use wtf8.FromValidUTF8Backed or audit in fromValidUTF8Allow",
										p.fset.Position(node.Pos()), owner)
								}
							}
							if callee == bigIntToStringObj {
								if bigIntToStringAllow[owner] != "" {
									usedBigIntToStringAllow[owner] = true
								} else {
									t.Errorf("%v: %s calls BigIntToString; use BigIntToStringBacked or audit in bigIntToStringAllow",
										p.fset.Position(node.Pos()), owner)
								}
							}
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
											t.Errorf("%v: %s passes builder.String() directly to %s; use NewStdBuilderString, NewBuilderString, or NewBackedString instead",
												p.fset.Position(node.Pos()), owner, name)
										}
									}
								}
							}
						case *ast.SelectorExpr:
							if p.info.Uses[node.Sel] == backedStrField {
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
		for _, name := range slices.Sorted(maps.Keys(builderStringReturnAllow)) {
			if !usedBuilderReturnAllow[name] {
				t.Errorf("%s needs no builderStringReturnAllow entry", name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(fromValidUTF8Allow)) {
			if !usedFromValidUTF8Allow[name] {
				t.Errorf("%s needs no fromValidUTF8Allow entry", name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(bigIntToStringAllow)) {
			if !usedBigIntToStringAllow[name] {
				t.Errorf("%s needs no bigIntToStringAllow entry", name)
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
			if fun.Sel.Name == "WriteString" || fun.Sel.Name == "TryWriteString" || fun.Sel.Name == "EqualString" {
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

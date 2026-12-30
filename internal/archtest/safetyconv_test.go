// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
)

// floatToInt64Allowlist lists non-numconv functions whose raw int64(float64) conversions have
// been verified against explicit range bounds (preventing arm64 2**63 saturation bugs).
var floatToInt64Allowlist = map[string]string{
	"xmath.isOdd": "bounded by 1<<53",
	"runtime/internal/heap.CompareInt64Number":            "bounded to [-2**63, 2**63)",
	"runtime/internal/heap.RealmNumberToString":           "bounded to [-9_999_999, 99_999_999]",
	"runtime/quiet.ArrayAtKernel":                         "clamped to [0, len)",
	"datetime.modulo":                                     "bounded by maxExactInt",
	"datetime.clockFields":                                "bounded by maxExactInt",
	"datetime.daysInYear":                                 "bounded by maxExactInt",
	"datetime.WeekDay":                                    "bounded by maxExactInt",
	"datetime.yearMonth":                                  "bounded by 1<<62",
	"datetime.HourFromTime":                               "bounded by maxTime",
	"datetime.MinFromTime":                                "bounded by maxTime",
	"datetime.SecFromTime":                                "bounded by maxTime",
	"datetime.locationZone.Offset":                        "bounded by maxTime",
	"runtime/engine.agent.execFast":                       "guarded by numconv.InInt64Range",
	"runtime/engine.agent.exec":                           "guarded by numconv.InInt64Range",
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
}

// TestFloatToInt64Conversions checks that raw int64(<float64>) conversions outside
// internal/numconv are explicitly audited, preventing arm64 2**63 saturation bugs.
func TestFloatToInt64Conversions(t *testing.T) {
	t.Parallel()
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

// TestNarrowingIntConversions checks that explicit int(int64|uint64|uint32) and
// uint(int64|uint64) conversions across all non-test runtime packages in the module are audited
// against 32-bit truncation and sign-wrap bugs via //ekuma:bounded-narrow directives.
func TestNarrowingIntConversions(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		const (
			maxTargetInt  int64  = math.MaxInt32
			minTargetInt  int64  = math.MinInt32
			maxTargetUint uint64 = math.MaxUint32
		)

		// isSafeWidthType reports whether t always fits within a target int (for non-negative or signed).
		isSmallSignedOrInt := func(t types.Type) bool {
			b, ok := t.Underlying().(*types.Basic)
			if !ok {
				return false
			}
			switch b.Kind() {
			case types.Int, types.Int8, types.Int16, types.Int32, types.Uint8, types.Uint16:
				return true
			}
			return false
		}

		isSmallIntConst := func(p *checkedPackage, expr ast.Expr, dstKind types.BasicKind) bool {
			// Recognize math.MaxInt / math.MinInt / math.MaxUint as target-safe bounds on all GOARCH.
			if sel, ok := ast.Unparen(expr).(*ast.SelectorExpr); ok {
				if c, ok := used(p.info.Uses[sel.Sel]).(*types.Const); ok && c.Pkg() != nil && c.Pkg().Path() == "math" {
					switch c.Name() {
					case "MaxInt", "MinInt":
						return dstKind == types.Int
					case "MaxUint":
						return dstKind == types.Uint
					}
				}
			}
			tv, ok := p.info.Types[expr]
			if !ok || tv.Value == nil || tv.Value.Kind() != constant.Int {
				return false
			}
			if dstKind == types.Uint {
				u, ok := constant.Uint64Val(tv.Value)
				return ok && u <= maxTargetUint
			}
			v, ok := constant.Int64Val(tv.Value)
			return ok && v >= minTargetInt && v <= maxTargetInt
		}

		isNonNegExpr := func(p *checkedPackage, expr ast.Expr, nonNegVars map[*types.Var]bool) bool {
			expr = ast.Unparen(expr)
			if t := p.info.TypeOf(expr); t != nil {
				if b, ok := t.Underlying().(*types.Basic); ok && b.Info()&types.IsUnsigned != 0 {
					return true
				}
			}
			if tv, ok := p.info.Types[expr]; ok && tv.Value != nil && tv.Value.Kind() == constant.Int {
				if v, ok := constant.Int64Val(tv.Value); ok && v >= 0 {
					return true
				}
			}
			if id, ok := expr.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok && nonNegVars[v] {
					return true
				}
			}
			if call, ok := expr.(*ast.CallExpr); ok {
				if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
					if bi, ok := p.info.Uses[id].(*types.Builtin); ok && (bi.Name() == "len" || bi.Name() == "cap") {
						return true
					}
					if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "max" {
						for _, arg := range call.Args {
							if tv, ok := p.info.Types[arg]; ok && tv.Value != nil && tv.Value.Kind() == constant.Int {
								if v, ok := constant.Int64Val(tv.Value); ok && v >= 0 {
									return true
								}
							}
						}
					}
				}
			}
			return false
		}

		// isBoundedIntExpr reports whether expr is provably within [minTargetInt, maxTargetInt]
		// (or [0, maxTargetUint] when dstKind == types.Uint).
		var isBoundedIntExpr func(p *checkedPackage, expr ast.Expr, dstKind types.BasicKind, safeVars map[*types.Var]bool, nonNegVars map[*types.Var]bool, depth int) bool
		isBoundedIntExpr = func(p *checkedPackage, expr ast.Expr, dstKind types.BasicKind, safeVars map[*types.Var]bool, nonNegVars map[*types.Var]bool, depth int) bool {
			if expr == nil || depth > 4 {
				return false
			}
			expr = ast.Unparen(expr)
			if isSmallIntConst(p, expr, dstKind) {
				return true
			}
			if t := p.info.TypeOf(expr); t != nil && isSmallSignedOrInt(t) {
				return true
			}
			if id, ok := expr.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok && safeVars[v] {
					return true
				}
			}
			switch e := expr.(type) {
			case *ast.BinaryExpr:
				switch e.Op {
				case token.AND:
					// x & mask where mask is a non-negative constant <= maxTargetInt or uint32/uint64(len(s)-1).
					for _, side := range []ast.Expr{e.X, e.Y} {
						if tv, ok := p.info.Types[side]; ok && tv.Value != nil && tv.Value.Kind() == constant.Int {
							if u, ok := constant.Uint64Val(tv.Value); ok {
								if dstKind == types.Uint && u <= maxTargetUint {
									return true
								}
								if dstKind == types.Int && u <= uint64(maxTargetInt) {
									return true
								}
							}
						}
						if call, ok := ast.Unparen(side).(*ast.CallExpr); ok && len(call.Args) == 1 && p.info.Types[call.Fun].IsType() {
							if isSmallSignedOrInt(p.info.TypeOf(call.Args[0])) {
								return true
							}
						}
					}
				case token.SHR:
					// Unsigned right shift that reduces bit width below target int width.
					if tv, ok := p.info.Types[e.Y]; ok && tv.Value != nil && tv.Value.Kind() == constant.Int {
						if shift, ok := constant.Int64Val(tv.Value); ok && shift > 0 {
							if xt, ok := p.info.TypeOf(e.X).Underlying().(*types.Basic); ok {
								switch xt.Kind() {
								case types.Uint64:
									if (dstKind == types.Int && shift >= 33) || (dstKind == types.Uint && shift >= 32) {
										return true
									}
								case types.Uint32:
									if dstKind == types.Int && shift >= 1 {
										return true
									}
								case types.Int64:
									if dstKind == types.Int && shift >= 33 {
										return true
									}
								}
							}
						}
					}
				case token.REM:
					// x % K where |K| <= maxTargetInt.
					if tv, ok := p.info.Types[e.Y]; ok && tv.Value != nil && tv.Value.Kind() == constant.Int {
						if v, ok := constant.Int64Val(tv.Value); ok && v != 0 && v >= minTargetInt && v <= maxTargetInt {
							return true
						}
					}
				}
			case *ast.CallExpr:
				// Type conversion from a smaller/int type: int64(intExpr), uint64(intExpr).
				if len(e.Args) == 1 && p.info.Types[e.Fun].IsType() {
					if t := p.info.TypeOf(e.Args[0]); t != nil && isSmallSignedOrInt(t) {
						return true
					}
				}
				if id, ok := ast.Unparen(e.Fun).(*ast.Ident); ok {
					if bi, ok := p.info.Uses[id].(*types.Builtin); ok {
						switch bi.Name() {
						case "min":
							// min(args...) has upper bound <= maxTargetInt if any arg does;
							// for signed int, also require non-negativity (unsigned type or all args >= 0 or wrapped in max(0, ...)).
							hasUpper := false
							for _, arg := range e.Args {
								if isBoundedIntExpr(p, arg, dstKind, safeVars, nonNegVars, depth+1) {
									hasUpper = true
									break
								}
							}
							if hasUpper {
								if isNonNegExpr(p, e, nonNegVars) {
									return true
								}
								allNonNeg := true
								for _, arg := range e.Args {
									if !isNonNegExpr(p, arg, nonNegVars) {
										allNonNeg = false
										break
									}
								}
								if allNonNeg {
									return true
								}
							}
						case "max":
							// max(lo, min(..., hi)) where every arg is bounded or lo >= 0 and another arg has upper bound.
							allBounded := len(e.Args) > 0
							for _, arg := range e.Args {
								if !isBoundedIntExpr(p, arg, dstKind, safeVars, nonNegVars, depth+1) {
									allBounded = false
									break
								}
							}
							if allBounded {
								return true
							}
						}
					}
				}
			}
			return false
		}

		// extractGuardedVars inspects a condition expr and records variables proved to fit in int
		// when the condition is true (positive=true) or false (positive=false, e.g. after early return).
		extractGuardedVars := func(p *checkedPackage, cond ast.Expr, positive bool, safeVars map[*types.Var]bool, nonNegVars map[*types.Var]bool) {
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

			// Track per-var lower/upper bounds seen in this condition.
			hasUpper := map[*types.Var]bool{}
			hasLower := map[*types.Var]bool{}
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
					case token.EQL:
						op = token.NEQ
					case token.NEQ:
						op = token.EQL
					default:
						continue
					}
				}
				// Check int64(int(v)) == v or v == int64(int(v)).
				if op == token.EQL {
					checkRoundTrip := func(a, b ast.Expr) {
						id, ok := ast.Unparen(b).(*ast.Ident)
						if !ok {
							return
						}
						v, ok := p.info.Uses[id].(*types.Var)
						if !ok {
							return
						}
						outer, ok := ast.Unparen(a).(*ast.CallExpr)
						if !ok || len(outer.Args) != 1 || !p.info.Types[outer.Fun].IsType() {
							return
						}
						inner, ok := ast.Unparen(outer.Args[0]).(*ast.CallExpr)
						if !ok || len(inner.Args) != 1 || !p.info.Types[inner.Fun].IsType() {
							return
						}
						if innerID, ok := ast.Unparen(inner.Args[0]).(*ast.Ident); ok && p.info.Uses[innerID] == v {
							if bt, ok := p.info.TypeOf(inner.Fun).Underlying().(*types.Basic); ok && bt.Kind() == types.Int {
								safeVars[v] = true
							}
						}
					}
					checkRoundTrip(bin.X, bin.Y)
					checkRoundTrip(bin.Y, bin.X)
					continue
				}

				// Unwrap uint(v) or uint64(v) in comparisons like uint(i) < uint(n) or uint64(i) <= math.MaxInt.
				unwrapVar := func(e ast.Expr) (*types.Var, bool) {
					e = ast.Unparen(e)
					unsignedWrap := false
					if call, ok := e.(*ast.CallExpr); ok && len(call.Args) == 1 && p.info.Types[call.Fun].IsType() {
						if bt, ok := p.info.TypeOf(call.Fun).Underlying().(*types.Basic); ok && bt.Info()&types.IsUnsigned != 0 {
							unsignedWrap = true
							e = ast.Unparen(call.Args[0])
						}
					}
					id, ok := e.(*ast.Ident)
					if !ok {
						return nil, false
					}
					v, ok := p.info.Uses[id].(*types.Var)
					if !ok {
						return nil, false
					}
					if !unsignedWrap {
						if bt, ok := v.Type().Underlying().(*types.Basic); ok && bt.Info()&types.IsUnsigned != 0 {
							unsignedWrap = true
						}
					}
					return v, unsignedWrap
				}

				isUpperBoundExpr := func(e ast.Expr) bool {
					e = ast.Unparen(e)
					if isSmallIntConst(p, e, types.Int) {
						return true
					}
					if call, ok := e.(*ast.CallExpr); ok && len(call.Args) == 1 && p.info.Types[call.Fun].IsType() {
						if t := p.info.TypeOf(call.Args[0]); t != nil && isSmallSignedOrInt(t) {
							return true
						}
					}
					return false
				}

				isLowerBoundExpr := func(e ast.Expr) bool {
					return isSmallIntConst(p, e, types.Int)
				}

				handleRel := func(lhs, rhs ast.Expr, rel token.Token) {
					v, unsignedWrap := unwrapVar(lhs)
					if v == nil {
						return
					}
					switch rel {
					case token.LSS, token.LEQ:
						if isUpperBoundExpr(rhs) {
							hasUpper[v] = true
							if unsignedWrap || nonNegVars[v] {
								hasLower[v] = true
								nonNegVars[v] = true
							}
						}
					case token.GTR, token.GEQ:
						if isLowerBoundExpr(rhs) {
							hasLower[v] = true
							if tv, ok := p.info.Types[rhs]; ok && tv.Value != nil && tv.Value.Kind() == constant.Int {
								if val, ok := constant.Int64Val(tv.Value); ok && val >= 0 {
									nonNegVars[v] = true
								}
							}
						}
					}
				}
				handleRel(bin.X, bin.Y, op)
				// Also handle flipped comparisons: bound > v -> v < bound.
				var flipped token.Token
				switch op {
				case token.LSS:
					flipped = token.GTR
				case token.LEQ:
					flipped = token.GEQ
				case token.GTR:
					flipped = token.LSS
				case token.GEQ:
					flipped = token.LEQ
				}
				if flipped != 0 {
					handleRel(bin.Y, bin.X, flipped)
				}
			}
			for v := range hasUpper {
				if hasLower[v] || nonNegVars[v] {
					safeVars[v] = true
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
				// cx.Throw* or panic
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

		var dirs *directiveIndex
		for _, p := range prog.pkgs {
			if !isRuntimeModulePkg(p.path) || p.path == modulePath+"/internal/limits" {
				continue
			}
			if dirs == nil {
				dirs = newDirectiveIndex(p.fset)
			}
			for _, file := range p.files {
				dirs.addFile(file)
				if isDebugOrValidateFunc(&p, file, &ast.FuncDecl{Name: ast.NewIdent("")}) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil || isDebugOrValidateFunc(&p, file, fn) {
						continue
					}
					owner := shortOwner(&p, fn)

					checkExprs := func(root ast.Node, safeVars, nonNegVars map[*types.Var]bool) {
						if root == nil {
							return
						}
						ast.Inspect(root, func(n ast.Node) bool {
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
							if isBoundedIntExpr(&p, call.Args[0], dst.Kind(), safeVars, nonNegVars, 0) {
								return true
							}
							if dirs.consumeEnclosingStmt(file, dirBoundedNarrow, fn.Body, call) {
								return true
							}
							t.Errorf("%v: %s narrows %s to %s; use limits.NarrowInt/ClampInt or annotate with //ekuma:bounded-narrow", p.fset.Position(call.Pos()), owner, src.Name(), dst.Name())
							return true
						})
					}

					invalidate := func(safeVars, nonNegVars map[*types.Var]bool, root ast.Node) {
						if root == nil {
							return
						}
						ast.Inspect(root, func(n ast.Node) bool {
							switch s := n.(type) {
							case *ast.AssignStmt:
								for _, lhs := range s.Lhs {
									if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
										if v, ok := p.info.Uses[id].(*types.Var); ok {
											delete(safeVars, v)
											delete(nonNegVars, v)
										}
									}
								}
							case *ast.IncDecStmt:
								if id, ok := ast.Unparen(s.X).(*ast.Ident); ok {
									if v, ok := p.info.Uses[id].(*types.Var); ok {
										delete(safeVars, v)
										delete(nonNegVars, v)
									}
								}
							}
							return true
						})
					}

					var walkStmts func(stmts []ast.Stmt, parentSafe, parentNonNeg map[*types.Var]bool)
					walkStmts = func(stmts []ast.Stmt, parentSafe, parentNonNeg map[*types.Var]bool) {
						safeVars := maps.Clone(parentSafe)
						if safeVars == nil {
							safeVars = map[*types.Var]bool{}
						}
						nonNegVars := maps.Clone(parentNonNeg)
						if nonNegVars == nil {
							nonNegVars = map[*types.Var]bool{}
						}
						for _, stmt := range stmts {
							switch s := stmt.(type) {
							case *ast.AssignStmt:
								for _, rhs := range s.Rhs {
									checkExprs(rhs, safeVars, nonNegVars)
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
												delete(safeVars, v)
												delete(nonNegVars, v)
												if isBoundedIntExpr(&p, s.Rhs[j], types.Int, safeVars, nonNegVars, 0) {
													safeVars[v] = true
												}
												if isNonNegExpr(&p, s.Rhs[j], nonNegVars) {
													nonNegVars[v] = true
												}
											}
										}
									}
								} else {
									invalidate(safeVars, nonNegVars, s)
								}
							case *ast.IfStmt:
								if s.Init != nil {
									walkStmts([]ast.Stmt{s.Init}, safeVars, nonNegVars)
									invalidate(safeVars, nonNegVars, s.Init)
								}
								checkExprs(s.Cond, safeVars, nonNegVars)
								thenSafe := maps.Clone(safeVars)
								thenNonNeg := maps.Clone(nonNegVars)
								extractGuardedVars(&p, s.Cond, true, thenSafe, thenNonNeg)
								walkStmts(s.Body.List, thenSafe, thenNonNeg)
								if s.Else != nil {
									elseSafe := maps.Clone(safeVars)
									elseNonNeg := maps.Clone(nonNegVars)
									extractGuardedVars(&p, s.Cond, false, elseSafe, elseNonNeg)
									if blk, ok := s.Else.(*ast.BlockStmt); ok {
										walkStmts(blk.List, elseSafe, elseNonNeg)
									} else {
										walkStmts([]ast.Stmt{s.Else}, elseSafe, elseNonNeg)
									}
								}
								if bodyExits(s.Body) {
									extractGuardedVars(&p, s.Cond, false, safeVars, nonNegVars)
								}
								invalidate(safeVars, nonNegVars, s.Body)
								if s.Else != nil {
									invalidate(safeVars, nonNegVars, s.Else)
								}
							case *ast.BlockStmt:
								walkStmts(s.List, safeVars, nonNegVars)
								invalidate(safeVars, nonNegVars, s)
							case *ast.ForStmt:
								loopSafe := maps.Clone(safeVars)
								loopNonNeg := maps.Clone(nonNegVars)
								invalidate(loopSafe, loopNonNeg, s.Body)
								invalidate(loopSafe, loopNonNeg, s.Post)
								if s.Init != nil {
									walkStmts([]ast.Stmt{s.Init}, loopSafe, loopNonNeg)
								}
								checkExprs(s.Cond, loopSafe, loopNonNeg)
								if s.Cond != nil {
									extractGuardedVars(&p, s.Cond, true, loopSafe, loopNonNeg)
								}
								checkExprs(s.Post, loopSafe, loopNonNeg)
								walkStmts(s.Body.List, loopSafe, loopNonNeg)
								invalidate(safeVars, nonNegVars, s)
							case *ast.RangeStmt:
								checkExprs(s.X, safeVars, nonNegVars)
								loopSafe := maps.Clone(safeVars)
								loopNonNeg := maps.Clone(nonNegVars)
								invalidate(loopSafe, loopNonNeg, s.Body)
								walkStmts(s.Body.List, loopSafe, loopNonNeg)
								invalidate(safeVars, nonNegVars, s)
							case *ast.SwitchStmt:
								if s.Init != nil {
									checkExprs(s.Init, safeVars, nonNegVars)
								}
								checkExprs(s.Tag, safeVars, nonNegVars)
								walkStmts(s.Body.List, safeVars, nonNegVars)
								invalidate(safeVars, nonNegVars, s)
							case *ast.TypeSwitchStmt:
								if s.Init != nil {
									checkExprs(s.Init, safeVars, nonNegVars)
								}
								checkExprs(s.Assign, safeVars, nonNegVars)
								walkStmts(s.Body.List, safeVars, nonNegVars)
								invalidate(safeVars, nonNegVars, s)
							case *ast.CaseClause:
								for _, e := range s.List {
									checkExprs(e, safeVars, nonNegVars)
								}
								walkStmts(s.Body, safeVars, nonNegVars)
							case *ast.SelectStmt:
								walkStmts(s.Body.List, safeVars, nonNegVars)
								invalidate(safeVars, nonNegVars, s)
							case *ast.CommClause:
								checkExprs(s.Comm, safeVars, nonNegVars)
								walkStmts(s.Body, safeVars, nonNegVars)
							case *ast.LabeledStmt:
								walkStmts([]ast.Stmt{s.Stmt}, safeVars, nonNegVars)
							default:
								checkExprs(stmt, safeVars, nonNegVars)
								invalidate(safeVars, nonNegVars, stmt)
							}
						}
					}
					walkStmts(fn.Body.List, nil, nil)
				}
			}
		}
		if dirs != nil {
			dirs.reportErrors(t, dirBoundedNarrow)
		}
	})
}

// TestTemporalSlotConstructors checks that Temporal internal slot structs in internal/builtin
// are constructed only through their limit-validating make*Slots constructors, preventing new
// conversion paths from bypassing range checks.
func TestTemporalSlotConstructors(t *testing.T) {
	t.Parallel()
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

// bigIntConstructorUsers lists non-test functions outside internal/runtime/internal/heap that intentionally
// call unchecked heap BigInt constructors (NewBigInt, NewBigIntFromWords, BigIntFromInt64,
// SetBigInt64, ArithBigInt64, ValueAccumulateBigInt) instead of ExecutionContext.NewBigInt*.
// Every new BigInt fast path or construction site must verify MaxBigIntResultBits (including
// sub-64-bit limits) before being added here.
var bigIntConstructorUsers = map[string]string{
	"runtime/engine.ExecutionContext.NewBigInt":       "checked wrapper: calls CheckBigIntBits",
	"runtime/engine.ExecutionContext.NewBigIntInt64":  "checked wrapper: calls CheckBigIntBits when below MaxBigInt64Bits",
	"runtime/engine.ExecutionContext.NewBigIntUint64": "checked wrapper: calls CheckBigIntBits",
	"runtime/engine.ExecutionContext.HostBigInt":      "checked wrapper: calls CheckBigIntBits before BigIntFromInt64 or NewBigInt",
	"runtime/engine.HostBigIntUnpolled":               "checked wrapper: panics above MaxBigIntBits",
	"runtime/engine.ExecutionContext.makeBigIntInto":  "calls CheckBigIntBits before NewBigIntFromWords or AccumulateBigInt",
	"runtime/engine.ExecutionContext.addSubBigInts":   "calls CheckBigIntBits before NewBigInt",
	"runtime/engine.ExecutionContext.mulBigInts":      "returns 0n or calls CheckBigIntBits before NewBigInt",
	"runtime/engine.ExecutionContext.addValues":       "guarded by MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"runtime/engine.ExecutionContext.arith":           "fast path guarded by MaxBigIntResultBits >= storage.MaxBigInt64Bits; slow path checks CheckBigIntBits (div/mod do not grow magnitude)",
	"runtime/engine.ExecutionContext.negate":          "negation preserves magnitude bit length",
	"runtime/engine.ExecutionContext.bitNot":          "fast path guarded by MaxBigIntResultBits >= storage.MaxBigInt64Bits; slow path calls CheckBigIntBits",
	"runtime/engine.ExecutionContext.step":            "fast path guarded by MaxBigIntResultBits >= storage.MaxBigInt64Bits; slow path passes +/-1n to addBigInts",
	"runtime/engine.ExecutionContext.linkFunc":        "links BigInt constant literals bounded during parsing by MaxBigIntBits",
	"runtime/engine.agent.exec":                       "guarded by ag.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"runtime/engine.agent.execFast":                   "guarded by ag.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"runtime/engine.agent.execQuiet":                  "guarded by ag.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"runtime/engine.agent.quietBigInt64":              "guarded by ag.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
	"runtime/quiet.BigIntConstructorKernel":           "guarded by q.Realm.MaxBigIntResultBits >= storage.MaxBigInt64Bits",
}

// TestBigIntConstructorBoundary checks that direct references to unchecked heap BigInt
// constructors outside internal/runtime/internal/heap are confined to an explicit allowlist, so new BigInt
// fast paths or built-ins cannot silently bypass MaxBigIntResultBits (including sub-64-bit limits).
func TestBigIntConstructorBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var storagePkg *types.Package
		for _, p := range prog.engine {
			if p.path == storagePath {
				storagePkg = p.pkg
				break
			}
		}
		if storagePkg == nil {
			t.Fatal("internal/runtime/internal/heap package not found")
		}

		guarded := map[types.Object]string{}
		for _, name := range []string{
			"NewBigInt",
			"NewBigIntFromWords",
			"BigIntFromInt64",
			"SetBigInt64",
			"ArithBigInt64",
			"ValueAccumulateBigInt",
		} {
			obj := storagePkg.Scope().Lookup(name)
			if obj == nil {
				t.Fatalf("runtime/internal/heap.%s not found", name)
			}
			guarded[obj] = "runtime/internal/heap." + name
		}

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

const limitsPath = modulePath + "/internal/limits"

// maxStringLengthConstUsers lists non-test functions outside internal/limits that intentionally
// reference limits.MaxStringLength instead of the active runtime limits.StringLength() accessor.
var maxStringLengthConstUsers = map[string]string{
	"ekuma.VM.hostErrorMessage":                      "diagnostic host error message clipping must not truncate under shrunk JS string limits",
	"ekuma.Realm.newSyntheticModule":                 "context-free host API panic invariant on export names",
	"json.writer.appendNumber":                       "guards unchecked fast path that assumes unshrunk buffer capacity",
	"json.writer.appendPrimitives":                   "guards unchecked fast path that assumes unshrunk buffer capacity",
	"json.writer.serializeArray":                     "guards unchecked fast path that assumes unshrunk buffer capacity",
	"parser.init":                                    "initializes parser-local maxTokenBytes test knob",
	"runtime/engine.ExecutionContext.newErrorBacked": "diagnostic error message clipping must not truncate under shrunk JS string limits",
	"runtime/engine.mustFitHostString":               "host-panic storage invariant for PanicOnOverflow and unpolled host strings",
	"runtime/engine.SyntaxError.Error":               "diagnostic syntax error clipping must not truncate under shrunk JS string limits",
	"runtime/engine.SyntaxError.messageWithPosition": "diagnostic syntax error clipping must not truncate under shrunk JS string limits",
	"runtime/internal/heap.errorStackString":         "diagnostic stack trace formatting must not truncate under shrunk JS string limits",
	"runtime/internal/heap.Object.cachesUTF16":       "32-bit stringPos cursor representation invariant on already-allocated strings",
	"runtime/internal/heap.Object.substring":         "32-bit stringPos cursor representation invariant on already-allocated strings",
}

// maxBufferLengthConstUsers lists non-test functions outside internal/limits that intentionally
// reference limits.MaxBufferLength instead of the active runtime limits.BufferLength() accessor.
var maxBufferLengthConstUsers = map[string]string{
	"ekuma.Realm.NewArrayBuffer": "context-free host API panic invariant on caller-supplied slice",
}

// TestMaxStringLengthBoundary checks that direct references to limits.MaxStringLength and
// limits.MaxBufferLength in non-test packages outside internal/limits are confined to explicit
// architectural/diagnostic allowlists so JS string and buffer creation paths always consult
// limits.StringLength() and limits.BufferLength().
func TestMaxStringLengthBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var limitsPkg *types.Package
		for _, p := range prog.pkgs {
			if p.path == limitsPath {
				limitsPkg = p.pkg
				break
			}
		}
		if limitsPkg == nil {
			t.Fatal("internal/limits package not found")
		}

		maxStrObj := limitsPkg.Scope().Lookup("MaxStringLength")
		if maxStrObj == nil {
			t.Fatal("limits.MaxStringLength not found")
		}
		maxBufObj := limitsPkg.Scope().Lookup("MaxBufferLength")
		if maxBufObj == nil {
			t.Fatal("limits.MaxBufferLength not found")
		}

		usedStrAllow := map[string]bool{}
		usedBufAllow := map[string]bool{}
		inspect := func(p *checkedPackage, node ast.Node, owner string) {
			ast.Inspect(node, func(n ast.Node) bool {
				id, ok := n.(*ast.Ident)
				if !ok {
					return true
				}
				switch used(p.info.Uses[id]) {
				case maxStrObj:
					if maxStringLengthConstUsers[owner] != "" {
						usedStrAllow[owner] = true
					} else {
						t.Errorf("%v: %s references limits.MaxStringLength; use limits.StringLength() or allowlist architectural/diagnostic use",
							p.fset.Position(id.Pos()), owner)
					}
				case maxBufObj:
					if maxBufferLengthConstUsers[owner] != "" {
						usedBufAllow[owner] = true
					} else {
						t.Errorf("%v: %s references limits.MaxBufferLength; use limits.BufferLength() or allowlist architectural/diagnostic use",
							p.fset.Position(id.Pos()), owner)
					}
				}
				return true
			})
		}

		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) || p.path == limitsPath {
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

		for _, name := range slices.Sorted(maps.Keys(maxStringLengthConstUsers)) {
			if !usedStrAllow[name] {
				t.Errorf("%s needs no maxStringLengthConstUsers entry", name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(maxBufferLengthConstUsers)) {
			if !usedBufAllow[name] {
				t.Errorf("%s needs no maxBufferLengthConstUsers entry", name)
			}
		}
	})
}

// stringConstructorUsers lists non-test functions outside internal/runtime/internal/heap that
// intentionally call unchecked heap string constructors ((*heap.RealmPart).New*String*,
// SharedString, SliceString, StringFromCodeUnits, CodePointsToString, UnitString,
// heap.RealmNew*String*, heap.RealmNumberToString, heap.RealmPackedShortString,
// heap.RealmShortString, heap.SmallIndexString, heap.Character, heap.SpaceInternIndexString)
// instead of checked ExecutionContext wrappers.
var stringConstructorUsers = map[string]string{
	"builtin.stringAt":                                             "extracts a single code unit from an already-allocated string",
	"builtin.stringFromCharCode":                                   "checks checkStringLength(cx, s.StringByteLength()) before returning",
	"builtin.unitStrings":                                          "extracts single code units from an already-allocated string",
	"runtime/engine.ExecutionContext.CodePointsToString":           "checked wrapper: checks limits.StringLength() and uses LimitedBuilder",
	"runtime/engine.ExecutionContext.ConcatStrings":                "checks limits.StringLength() before allocating concatenated string",
	"runtime/engine.ExecutionContext.HostString":                   "checked wrapper: checks checkHostStringLen for ThrowOnOverflow or PanicOnOverflow",
	"runtime/engine.ExecutionContext.HostStringUnpolled":           "host API wrapper: checks mustFitHostString",
	"runtime/engine.ExecutionContext.NewASCIIBuilderString":        "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.NewASCIIStringBytes":          "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.NewBackedString":              "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.NewBuilderString":             "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.NewChargedASCIIBuilderString": "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.NewChargedBuilderString":      "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.NewOwnedString":               "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.NewStdBuilderString":          "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.NewString":                    "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.ExistingString":               "wraps an already-allocated string without re-checking dynamic StringLength",
	"runtime/engine.ExecutionContext.NewStringBytes":               "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.NewStringWithBacking":         "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.SharedString":                 "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.SliceExistingString":          "slices an already-allocated subject string",
	"runtime/engine.ExecutionContext.SliceString":                  "checked wrapper: checks limits.StringLength()",
	"runtime/engine.ExecutionContext.StringFromCodeUnits":          "checked wrapper: checks limits.StringLength() and uses LimitedBuilder",
	"runtime/engine.ExecutionContext.appendString":                 "checks limits.StringLength() before allocating tail string",
	"runtime/engine.ExecutionContext.concat":                       "checks limits.StringLength() before allocating buffered string",
	"runtime/engine.ExecutionContext.concatASCIIBytesString":       "checks limits.StringLength() before allocating concatenated string",
	"runtime/engine.ExecutionContext.concatShort":                  "checks limits.StringLength() before packing short string",
	"runtime/engine.ExecutionContext.concatSmall":                  "checks limits.StringLength() before packing short string",
	"runtime/engine.ExecutionContext.concatStringASCIIBytes":       "checks limits.StringLength() before allocating concatenated string",
	"runtime/engine.ExecutionContext.concatenated":                 "caller checks limits.StringLength()",
	"runtime/engine.ExecutionContext.defineOwnProperty":            "extracts a single code unit from an already-allocated string",
	"runtime/engine.ExecutionContext.getIndex":                     "extracts a single code unit from an already-allocated string",
	"runtime/engine.ExecutionContext.getOwnProperty":               "extracts a single code unit from an already-allocated string",
	"runtime/engine.ExecutionContext.indexString":                  "checks checkStringLength(n) before returning index string",
	"runtime/engine.ExecutionContext.linkFunc":                     "links compile-time template literal strings",
	"runtime/engine.ExecutionContext.mapASCII":                     "checks limits.StringLength() before packing mapped short string",
	"runtime/engine.ExecutionContext.memoizedConcat":               "caller checks limits.StringLength()",
	"runtime/engine.ExecutionContext.newBuffered":                  "caller checks limits.StringLength()",
	"runtime/engine.ExecutionContext.newErrorBacked":               "diagnostic error message clipped to limits.MaxStringLength",
	"runtime/engine.ExecutionContext.padShort":                     "checks limits.StringLength() before packing padded short string",
	"runtime/engine.ExecutionContext.prependString":                "checks limits.StringLength() before allocating deque string",
	"runtime/engine.ExecutionContext.repeatShort":                  "checks limits.StringLength() before packing repeated short string",
	"runtime/engine.ExecutionContext.toWellFormedShort":            "checks limits.StringLength() before packing repaired short string",
	"runtime/engine.ExecutionContext.trimShortString":              "checks checkStringLength(trimmedN) before packing trimmed short string",
	"runtime/engine.agent.execFast":                                "checks limits.StringLength() on synthesized short strings; ASCII indexed reads extract from an already-allocated string",
	"runtime/engine.agent.execQuiet":                               "extracts a single code unit from an already-allocated string",
	"runtime/engine.agent.receiveNotificationsWith":                "settles Atomics.waitAsync promise with fixed 2-byte \"ok\" outside JS execution",
	"runtime/quiet.Context.LastMatchCapture":                       "slices an already-allocated subject string (NewOwnedString on surrogate-split repair is <= len(text))",
	"runtime/quiet.Context.NumberToString":                         "self-checking quiet helper: declines if byte length exceeds limits.StringLength()",
	"runtime/quiet.Context.newASCIIStringBytes":                    "self-checking quiet helper: declines if len(b) exceeds limits.StringLength()",
	"runtime/quiet.Context.newStdBuilderString":                    "self-checking quiet helper: declines if b.Len() exceeds limits.StringLength()",
	"runtime/quiet.Context.newString":                              "self-checking quiet helper: declines if len(s) exceeds limits.StringLength()",
	"runtime/quiet.Context.newStringBytes":                         "self-checking quiet helper: declines if len(b) exceeds limits.StringLength()",
	"runtime/quiet.ReplaceUnmodified":                              "uses wtf8.LimitedBuilder bounded by limits.StringLength()",
	"runtime/quiet.StringFromCharCodeKernel":                       "checks s.StringByteLength() <= limits.StringLength() before returning",
	"runtime/quiet.StringIteratorStep":                             "extracts a single code point from an already-allocated string",
	"runtime/quiet.StringReplaceKernel":                            "uses wtf8.LimitedBuilder bounded by limits.StringLength()",
	"runtime/quiet.UnitStringAt":                                   "extracts a single code unit from an already-allocated string",
	"runtime/quiet.replaceLiteralRegExp":                           "checks b.Len() <= limits.StringLength() before NewChargedBuilderString",
}

// TestStringConstructorBoundary checks that direct references to unchecked heap string
// constructors outside internal/runtime/internal/heap are confined to an explicit allowlist, so
// JS string creation paths cannot silently bypass limits.StringLength().
func TestStringConstructorBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var storagePkg *types.Package
		for _, p := range prog.engine {
			if p.path == storagePath {
				storagePkg = p.pkg
				break
			}
		}
		if storagePkg == nil {
			t.Fatal("internal/runtime/internal/heap package not found")
		}

		guarded := map[types.Object]string{}
		for _, name := range storagePkg.Scope().Names() {
			if (strings.HasPrefix(name, "RealmNew") && strings.Contains(name, "String")) ||
				name == "RealmNumberToString" ||
				name == "RealmPackedShortString" ||
				name == "RealmShortString" ||
				name == "SmallIndexString" ||
				name == "Character" ||
				name == "SpaceInternIndexString" {
				obj := storagePkg.Scope().Lookup(name)
				if fn, ok := obj.(*types.Func); ok {
					guarded[used(fn)] = "runtime/internal/heap." + name
				}
			}
		}
		tn, ok := storagePkg.Scope().Lookup("RealmPart").(*types.TypeName)
		if !ok {
			t.Fatal("runtime/internal/heap.RealmPart not found")
		}
		mset := types.NewMethodSet(types.NewPointer(tn.Type()))
		for method := range mset.Methods() {
			fn, ok := method.Obj().(*types.Func)
			if !ok {
				continue
			}
			name := fn.Name()
			if (strings.HasPrefix(name, "New") && strings.Contains(name, "String")) ||
				name == "SharedString" ||
				name == "SliceString" ||
				name == "StringFromCodeUnits" ||
				name == "CodePointsToString" ||
				name == "UnitString" {
				guarded[used(fn)] = "(*runtime/internal/heap.RealmPart)." + name
			}
		}
		if len(guarded) == 0 {
			t.Fatal("no heap string constructors discovered")
		}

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
				if stringConstructorUsers[owner] != "" {
					usedAllow[owner] = true
				} else {
					t.Errorf("%v: %s uses unchecked %s; use ExecutionContext string constructors or guard limits.StringLength() and allowlist",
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

		for _, name := range slices.Sorted(maps.Keys(stringConstructorUsers)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no stringConstructorUsers entry", name)
			}
		}
	})
}

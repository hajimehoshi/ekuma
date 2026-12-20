// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/ast"
	"go/token"
	"testing"
)

// TestModuleStatusBoundary enforces that Module.status is mutated only through
// Module.setStatus (so statusEpoch always advances), apart from initial
// construction of synthetic modules in ExecutionContext.CreateSyntheticModule.
func TestModuleStatusBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		statusField := prog.field(t, "Module", "status")
		allowed := []string{
			"Module.setStatus",
			"ExecutionContext.CreateSyntheticModule",
		}
		var setStatusWrites int
		for _, p := range prog.pkgs {
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					owner := prog.owner(&p, decl, allowed)
					ast.Inspect(decl, func(n ast.Node) bool {
						switch node := n.(type) {
						case *ast.AssignStmt:
							for _, lhs := range node.Lhs {
								sel, ok := ast.Unparen(lhs).(*ast.SelectorExpr)
								if !ok || p.info.Uses[sel.Sel] != statusField {
									continue
								}
								if owner == "Module.setStatus" {
									setStatusWrites++
									continue
								}
								t.Errorf("%v: direct write to Module.status in %s; use Module.setStatus", p.fset.Position(sel.Pos()), owner)
							}
						case *ast.IncDecStmt:
							if sel, ok := ast.Unparen(node.X).(*ast.SelectorExpr); ok && p.info.Uses[sel.Sel] == statusField {
								t.Errorf("%v: direct increment/decrement of Module.status in %s; use Module.setStatus", p.fset.Position(sel.Pos()), owner)
							}
						case *ast.UnaryExpr:
							if node.Op == token.AND {
								if sel, ok := ast.Unparen(node.X).(*ast.SelectorExpr); ok && p.info.Uses[sel.Sel] == statusField && owner != "Module.setStatus" {
									t.Errorf("%v: taking address of Module.status in %s", p.fset.Position(sel.Pos()), owner)
								}
							}
						case *ast.KeyValueExpr:
							if id, ok := node.Key.(*ast.Ident); ok && p.info.Uses[id] == statusField && owner != "ExecutionContext.CreateSyntheticModule" {
								t.Errorf("%v: direct initialization of Module.status in %s; use Module.setStatus", p.fset.Position(id.Pos()), owner)
							}
						}
						return true
					})
				}
			}
		}
		if setStatusWrites != 1 {
			t.Errorf("expected exactly 1 write to Module.status in Module.setStatus, got %d", setStatusWrites)
		}
	})
}

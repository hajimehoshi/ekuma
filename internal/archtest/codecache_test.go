// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/ast"
	"go/types"
	"testing"
)

func findFuncDecl(pkg *checkedPackage, funcName string) *ast.FuncDecl {
	for _, file := range pkg.files {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if ok && fd.Recv == nil && fd.Name.Name == funcName {
				return fd
			}
		}
	}
	return nil
}

func isScalarMemoryFieldType(t types.Type) bool {
	b, ok := types.Unalias(t).Underlying().(*types.Basic)
	if !ok {
		return false
	}
	return b.Info()&(types.IsBoolean|types.IsInteger|types.IsFloat|types.IsComplex) != 0
}

var codeCacheFuncScalarFields = map[string]bool{
	"SourceBackingLen":     true,
	"SuspendStride":        true,
	"NumCaches":            true,
	"NumGlobalCaches":      true,
	"Length":               true,
	"NumParams":            true,
	"ClearFrom":            true,
	"NumClear":             true,
	"NumRegs":              true,
	"LazyArgsReg":          true,
	"Strict":               true,
	"IsArrow":              true,
	"IsEval":               true,
	"IsGenerator":          true,
	"IsAsync":              true,
	"IsMethod":             true,
	"IsScript":             true,
	"IsConstructor":        true,
	"IsClassConstructor":   true,
	"IsDerived":            true,
	"IsDefaultConstructor": true,
	"NeedsExtra":           true,
	"NeedsHome":            true,
}

var srcposTableScalarFields = map[string]bool{
	"baseOffset":     true,
	"baseLine":       true,
	"baseCol":        true,
	"baseUTF16Col":   true,
	"linesMu":        true,
	"linesDone":      true,
	"ascii":          true,
	"codePointsMu":   true,
	"codePointsDone": true,
}

// TestCodeCacheEntrySizeCoversFuncFields verifies that every field of bytecode.Func is either an
// explicitly allowlisted fixed-size scalar or referenced by engine.codeCacheEntrySize, and that
// every non-scalar field of srcpos.Table is referenced by (*srcpos.Table).MemoryBytes.
func TestCodeCacheEntrySizeCoversFuncFields(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		bcPkg := findCheckedPackage(prog.pkgs, modulePath+"/internal/bytecode")
		if bcPkg == nil {
			t.Fatalf("package %s/internal/bytecode not found", modulePath)
		}
		funcObj := bcPkg.pkg.Scope().Lookup("Func")
		if funcObj == nil {
			t.Fatalf("type Func not found in %s", bcPkg.path)
		}
		funcStruct, ok := funcObj.Type().Underlying().(*types.Struct)
		if !ok {
			t.Fatalf("bytecode.Func is not a struct")
		}

		engPkg := findCheckedPackage(prog.pkgs, enginePath)
		if engPkg == nil {
			t.Fatalf("package %s not found", enginePath)
		}
		sizeFn := findFuncDecl(engPkg, "codeCacheEntrySize")
		if sizeFn == nil || sizeFn.Body == nil {
			t.Fatalf("codeCacheEntrySize not found in %s", enginePath)
		}
		sizeRefs := selectedFieldsInFunc(engPkg, sizeFn)

		seenFuncFields := map[string]bool{}
		for f := range funcStruct.Fields() {
			name := f.Name()
			seenFuncFields[name] = true
			if codeCacheFuncScalarFields[name] {
				if !isScalarMemoryFieldType(f.Type()) {
					t.Errorf("bytecode.Func.%s (%s) is listed as scalar in codeCacheFuncScalarFields but has non-scalar type; account for it in engine.codeCacheEntrySize", name, f.Type())
				}
				continue
			}
			if !sizeRefs[f] {
				t.Errorf("bytecode.Func.%s (%s) is not accounted for in engine.codeCacheEntrySize (and not listed in codeCacheFuncScalarFields)", name, f.Type())
			}
		}
		for name := range codeCacheFuncScalarFields {
			if !seenFuncFields[name] {
				t.Errorf("stale entry %q in codeCacheFuncScalarFields: field no longer exists on bytecode.Func", name)
			}
		}

		srcposPkg := findCheckedPackage(prog.pkgs, modulePath+"/internal/srcpos")
		if srcposPkg == nil {
			t.Fatalf("package %s/internal/srcpos not found", modulePath)
		}
		tableObj := srcposPkg.pkg.Scope().Lookup("Table")
		if tableObj == nil {
			t.Fatalf("type Table not found in %s", srcposPkg.path)
		}
		tableStruct, ok := tableObj.Type().Underlying().(*types.Struct)
		if !ok {
			t.Fatalf("srcpos.Table is not a struct")
		}
		memFn := findMethodDecl(srcposPkg, "Table", "MemoryBytes")
		if memFn == nil || memFn.Body == nil {
			t.Fatalf("(*srcpos.Table).MemoryBytes not found in %s", srcposPkg.path)
		}
		memRefs := selectedFieldsInFunc(srcposPkg, memFn)

		seenTableFields := map[string]bool{}
		for f := range tableStruct.Fields() {
			name := f.Name()
			seenTableFields[name] = true
			if srcposTableScalarFields[name] {
				continue
			}
			if !memRefs[f] {
				t.Errorf("srcpos.Table.%s (%s) is not accounted for in (*srcpos.Table).MemoryBytes", name, f.Type())
			}
		}
		for name := range srcposTableScalarFields {
			if !seenTableFields[name] {
				t.Errorf("stale entry %q in srcposTableScalarFields: field no longer exists on srcpos.Table", name)
			}
		}
	})
}

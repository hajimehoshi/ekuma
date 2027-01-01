// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/printer"
	"go/token"
	"go/types"
	"strings"
	"testing"
	"unicode"
)

const retentionPolicyPrefix = "//ekuma:retention-policy"

var forbiddenRetentionTokens = map[string]bool{
	"todo":        true,
	"fixme":       true,
	"tbd":         true,
	"temporary":   true,
	"convenience": true,
	"workaround":  true,
	"hack":        true,
}

type retentionTypeKey struct {
	pkgPath string
	name    string
}

var watchedRetentionTypes = map[retentionTypeKey]bool{
	{pkgPath: storagePath, name: "Object"}:          true,
	{pkgPath: storagePath, name: "RealmPart"}:       true,
	{pkgPath: storagePath, name: "FuncProto"}:       true,
	{pkgPath: storagePath, name: "Shape"}:           true,
	{pkgPath: storagePath, name: "Value"}:           true,
	{pkgPath: enginePath, name: "realm"}:            true,
	{pkgPath: enginePath, name: "Module"}:           true,
	{pkgPath: enginePath, name: "ExecutionContext"}: true,
}

var safeRetentionContainers = map[retentionTypeKey]bool{
	{pkgPath: "weak", name: "Pointer"}:                           true,
	{pkgPath: modulePath + "/internal/poll", name: "PeakMap"}:    true,
	{pkgPath: modulePath + "/internal/poll", name: "ShiftQueue"}: true,
	{pkgPath: modulePath + "/internal/cache", name: "WeakList"}:  true,
	{pkgPath: modulePath + "/internal/cache", name: "WeakMRU"}:   true,
	{pkgPath: enginePath, name: "weakWatcherList"}:               true,
	{pkgPath: enginePath, name: "cleanupChannel"}:                true,
}

var weakRetentionContainers = map[retentionTypeKey]bool{
	{pkgPath: "weak", name: "Pointer"}:                          true,
	{pkgPath: modulePath + "/internal/cache", name: "WeakList"}: true,
	{pkgPath: modulePath + "/internal/cache", name: "WeakMRU"}:  true,
	{pkgPath: enginePath, name: "weakWatcherList"}:              true,
}

type retentionDirective struct {
	reason string
	pos    token.Pos
	file   *ast.File
	target int // 1-based line number immediately following the comment group
	used   bool
}

type retentionDirectiveIndex struct {
	fset         *token.FileSet
	all          []*retentionDirective
	byTargetLine map[*ast.File]map[int][]*retentionDirective
	errors       []string
}

func newRetentionDirectiveIndex(fset *token.FileSet) *retentionDirectiveIndex {
	return &retentionDirectiveIndex{
		fset:         fset,
		byTargetLine: map[*ast.File]map[int][]*retentionDirective{},
	}
}

func hasForbiddenRetentionReason(reason string) bool {
	tokens := strings.FieldsFunc(strings.ToLower(reason), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, tok := range tokens {
		if forbiddenRetentionTokens[tok] {
			return true
		}
	}
	return false
}

func (idx *retentionDirectiveIndex) addFile(file *ast.File) {
	if idx.byTargetLine[file] != nil {
		return
	}
	lineMap := map[int][]*retentionDirective{}
	idx.byTargetLine[file] = lineMap
	for _, cg := range file.Comments {
		endLine := idx.fset.Position(cg.End()).Line
		targetLine := endLine + 1
		for _, c := range cg.List {
			rest, ok := strings.CutPrefix(c.Text, retentionPolicyPrefix)
			if !ok {
				continue
			}
			posStr := idx.fset.Position(c.Pos()).String()
			if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
				name := rest
				if i := strings.IndexAny(name, " \t"); i >= 0 {
					name = name[:i]
				}
				idx.errors = append(idx.errors, fmt.Sprintf("%s: unknown directive %s%s", posStr, retentionPolicyPrefix, name))
				continue
			}
			reason := strings.TrimSpace(rest)
			if reason == "" {
				idx.errors = append(idx.errors, fmt.Sprintf("%s: %s requires a non-empty reason", posStr, retentionPolicyPrefix))
				continue
			}
			if hasForbiddenRetentionReason(reason) {
				idx.errors = append(idx.errors, fmt.Sprintf("%s: %s uses forbidden justification %q", posStr, retentionPolicyPrefix, reason))
				continue
			}
			d := &retentionDirective{
				reason: reason,
				pos:    c.Pos(),
				file:   file,
				target: targetLine,
			}
			idx.all = append(idx.all, d)
			lineMap[targetLine] = append(lineMap[targetLine], d)
		}
	}
}

func (idx *retentionDirectiveIndex) consumeLine(file *ast.File, line int) bool {
	matched := false
	for _, d := range idx.byTargetLine[file][line] {
		d.used = true
		matched = true
	}
	return matched
}

func (idx *retentionDirectiveIndex) collectErrors() []string {
	errs := append([]string(nil), idx.errors...)
	for _, d := range idx.all {
		if !d.used {
			errs = append(errs, fmt.Sprintf("%v: stale or misattached %s directive (%q)", idx.fset.Position(d.pos), retentionPolicyPrefix, d.reason))
		}
	}
	return errs
}

func retentionKeyOf(named *types.Named) (retentionTypeKey, bool) {
	if named == nil {
		return retentionTypeKey{}, false
	}
	obj := named.Origin().Obj()
	if obj == nil || obj.Pkg() == nil {
		return retentionTypeKey{}, false
	}
	return retentionTypeKey{
		pkgPath: obj.Pkg().Path(),
		name:    obj.Name(),
	}, true
}

func isSafeRetentionContainer(typ types.Type) bool {
	typ = types.Unalias(typ)
	if ptr, ok := typ.(*types.Pointer); ok {
		typ = types.Unalias(ptr.Elem())
	}
	named, ok := typ.(*types.Named)
	if !ok {
		return false
	}
	key, ok := retentionKeyOf(named)
	return ok && safeRetentionContainers[key]
}

// containsWatchedStrongRef reports whether typ strongly retains any watched runtime type,
// traversing pointers, structs, arrays, slices, maps, and channels while stopping at weak
// container primitives and cycle guards.
func containsWatchedStrongRef(typ types.Type, visited map[types.Type]bool) bool {
	if typ == nil {
		return false
	}
	typ = types.Unalias(typ)
	if visited[typ] {
		return false
	}
	switch t := typ.(type) {
	case *types.Named:
		if key, ok := retentionKeyOf(t); ok {
			if weakRetentionContainers[key] {
				return false
			}
			if watchedRetentionTypes[key] {
				return true
			}
		}
		visited[t] = true
		return containsWatchedStrongRef(t.Underlying(), visited)
	case *types.Pointer:
		visited[t] = true
		return containsWatchedStrongRef(t.Elem(), visited)
	case *types.Slice:
		visited[t] = true
		return containsWatchedStrongRef(t.Elem(), visited)
	case *types.Array:
		visited[t] = true
		return containsWatchedStrongRef(t.Elem(), visited)
	case *types.Map:
		visited[t] = true
		return containsWatchedStrongRef(t.Key(), visited) || containsWatchedStrongRef(t.Elem(), visited)
	case *types.Chan:
		visited[t] = true
		return containsWatchedStrongRef(t.Elem(), visited)
	case *types.Struct:
		visited[t] = true
		for f := range t.Fields() {
			if containsWatchedStrongRef(f.Type(), visited) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// isStrongRetainingContainer reports whether fieldType is a map, slice, or non-empty fixed-size
// array (or pointer to one, not an automatically exempt safe container primitive) whose keys or
// elements strongly retain a watched runtime type.
func isStrongRetainingContainer(fieldType types.Type) bool {
	if fieldType == nil || isSafeRetentionContainer(fieldType) {
		return false
	}
	t := types.Unalias(fieldType)
	for {
		ptr, ok := t.Underlying().(*types.Pointer)
		if !ok {
			break
		}
		t = types.Unalias(ptr.Elem())
		if isSafeRetentionContainer(t) {
			return false
		}
	}
	switch u := t.Underlying().(type) {
	case *types.Slice:
		return containsWatchedStrongRef(u.Elem(), map[types.Type]bool{})
	case *types.Array:
		return u.Len() > 0 && containsWatchedStrongRef(u.Elem(), map[types.Type]bool{})
	case *types.Map:
		return containsWatchedStrongRef(u.Key(), map[types.Type]bool{}) || containsWatchedStrongRef(u.Elem(), map[types.Type]bool{})
	default:
		return false
	}
}

// checkStructRetention inspects structType declared in file for unannotated strong-retaining map or
// slice fields, returning error messages for any violations.
func checkStructRetention(
	fset *token.FileSet,
	file *ast.File,
	info *types.Info,
	dirs *retentionDirectiveIndex,
	exemptFields map[types.Object]bool,
	ownerName string,
	st *ast.StructType,
) []string {
	var errs []string
	if st == nil || st.Fields == nil {
		return nil
	}
	for _, field := range st.Fields.List {
		// Recurse into anonymous inline struct fields.
		if inlineSt, ok := field.Type.(*ast.StructType); ok {
			fieldName := ownerName + ".<anonymous>"
			if len(field.Names) > 0 {
				fieldName = ownerName + "." + field.Names[0].Name
			}
			errs = append(errs, checkStructRetention(fset, file, info, dirs, exemptFields, fieldName, inlineSt)...)
			continue
		}

		var fieldObjs []types.Object
		var fieldNames []string
		if len(field.Names) > 0 {
			for _, id := range field.Names {
				if id.Name == "_" {
					continue
				}
				fieldObjs = append(fieldObjs, used(info.Defs[id]))
				fieldNames = append(fieldNames, id.Name)
			}
		} else {
			fieldType := info.TypeOf(field.Type)
			fieldObjs = append(fieldObjs, nil)
			if fieldType != nil {
				fieldNames = append(fieldNames, types.TypeString(fieldType, nil))
			} else {
				fieldNames = append(fieldNames, "<embedded>")
			}
		}

		fieldType := info.TypeOf(field.Type)
		if !isStrongRetainingContainer(fieldType) {
			continue
		}

		// If every named field on this line is exempt, skip without consuming a directive.
		allExempt := len(fieldObjs) > 0
		for _, obj := range fieldObjs {
			if obj == nil || !exemptFields[obj] {
				allExempt = false
				break
			}
		}
		if allExempt {
			continue
		}

		fieldLine := fset.Position(field.Pos()).Line
		if dirs.consumeLine(file, fieldLine) {
			continue
		}

		for i, name := range fieldNames {
			if fieldObjs[i] != nil && exemptFields[fieldObjs[i]] {
				continue
			}
			errs = append(errs, fmt.Sprintf(
				"%v: %s.%s (%s) holds strong references to watched runtime objects; use a safe bounded/weak primitive or add //ekuma:retention-policy <reason>",
				fset.Position(field.Pos()),
				ownerName,
				name,
				types.TypeString(fieldType, func(pkg *types.Package) string { return pkg.Name() }),
			))
		}
	}
	return errs
}

func checkRetentionPackages(pkgs []checkedPackage, exemptFields map[types.Object]bool) []string {
	if len(pkgs) == 0 {
		return nil
	}
	dirs := newRetentionDirectiveIndex(pkgs[0].fset)
	for _, p := range pkgs {
		if !strings.HasPrefix(p.path, modulePath) {
			continue
		}
		for _, file := range p.files {
			dirs.addFile(file)
		}
	}

	var errs []string
	const runtimePrefix = modulePath + "/internal/runtime/"
	for _, p := range pkgs {
		if p.path != modulePath+"/internal/runtime" && !strings.HasPrefix(p.path, runtimePrefix) {
			continue
		}
		for _, file := range p.files {
			for _, decl := range file.Decls {
				gd, ok := decl.(*ast.GenDecl)
				if !ok || gd.Tok != token.TYPE {
					continue
				}
				for _, spec := range gd.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					errs = append(errs, checkStructRetention(p.fset, file, &p.info, dirs, exemptFields, ts.Name.Name, st)...)
				}
			}
		}
	}
	errs = append(errs, dirs.collectErrors()...)
	return errs
}

// TestRuntimeContainerRetention verifies that every map or slice struct field under
// internal/runtime/... holding strong references to GC-sensitive runtime objects either uses a
// safe bounded/weak primitive, is tracked by TestValueStorageOwnership, or carries a valid,
// non-stale //ekuma:retention-policy <reason> comment directly above the field.
func TestRuntimeContainerRetention(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		exempt := map[types.Object]bool{
			prog.field(t, "Object", "slots"):              true,
			prog.field(t, "objectTail", "elemsData"):      true,
			prog.field(t, "agent", "natives"):             true,
			prog.field(t, "agent", "openUpvals"):          true,
			prog.field(t, "generator", "openUpvals"):      true,
			prog.field(t, "generator", "scopes"):          true,
			prog.field(t, "frame", "scopes"):              true,
			prog.field(t, "asyncState", "queue"):          true,
			prog.field(t, "DisposeCapability", "stack"):   true,
			prog.field(t, "rejectionTracker", "promises"): true,
			prog.field(t, "jobQueue", "jobs"):             true,
			prog.field(t, "agent", "stack"):               true,
			prog.field(t, "agent", "frames"):              true,
			prog.field(t, "agent", "valueScratch"):        true,
		}
		for _, msg := range checkRetentionPackages(prog.pkgs, exempt) {
			t.Error(msg)
		}
	})
}

type retentionStubImporter func(path string) (*types.Package, error)

func (f retentionStubImporter) Import(path string) (*types.Package, error) {
	return f(path)
}

// TestRetentionPolicyDirectiveUnit verifies //ekuma:retention-policy parsing, attachment,
// blank-line detachment, empty/forbidden reason rejection, stale-directive detection, and
// automatic exemption of weak.Pointer, poll.PeakMap, poll.ShiftQueue, and cache.WeakMRU.
func TestRetentionPolicyDirectiveUnit(t *testing.T) {
	t.Parallel()

	typecheck := func(t *testing.T, src string) checkedPackage {
		t.Helper()
		fset := token.NewFileSet()
		stubPkgs := map[string]string{
			"weak": `package weak
type Pointer[T any] struct{ p *T }
`,
			modulePath + "/internal/poll": `package poll
type PeakMap[K comparable, V any] struct{ m map[K]V }
type ShiftQueue[T any] struct{ s []T }
`,
			modulePath + "/internal/cache": `package cache
type WeakMRU[T any] struct{ s []T }
`,
			storagePath: `package heap
type Object struct{}
type RealmPart struct{}
type FuncProto struct{}
type Shape struct{}
type Value struct{ o *Object }
`,
		}
		checked := map[string]*types.Package{}
		imp := retentionStubImporter(func(path string) (*types.Package, error) {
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
			cfg := types.Config{}
			p, err := cfg.Check(path, fset, []*ast.File{f}, nil)
			if err != nil {
				return nil, err
			}
			checked[path] = p
			return p, nil
		})
		file, err := parser.ParseFile(fset, "sample.go", src, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse failed: %v", err)
		}
		info := types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Instances:  map[*ast.Ident]types.Instance{},
		}
		cfg := types.Config{
			Importer: imp,
		}
		pkgPath := modulePath + "/internal/runtime/testpkg"
		pkg, err := cfg.Check(pkgPath, fset, []*ast.File{file}, &info)
		if err != nil {
			t.Fatalf("typecheck failed: %v", err)
		}
		return checkedPackage{
			path:  pkgPath,
			pkg:   pkg,
			fset:  fset,
			files: []*ast.File{file},
			info:  info,
		}
	}

	t.Run("attachment_and_missing_directive", func(t *testing.T) {
		src := `package testpkg
import "github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"

type wrapper struct {
	v heap.Value
}

type sample struct {
	//ekuma:retention-policy bounded by compile-time constant
	annotated []*heap.Object
	unannotated map[string]*wrapper
	plainInts []int
}
`
		pkg := typecheck(t, src)
		errs := checkRetentionPackages([]checkedPackage{pkg}, nil)
		if len(errs) != 1 || !strings.Contains(errs[0], "sample.unannotated") {
			t.Errorf("expected 1 error for sample.unannotated, got %v", errs)
		}
	})

	t.Run("blank_line_detachment", func(t *testing.T) {
		src := `package testpkg
import "github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"

type sample struct {
	//ekuma:retention-policy detached by blank line

	objs []*heap.Object
}
`
		pkg := typecheck(t, src)
		errs := checkRetentionPackages([]checkedPackage{pkg}, nil)
		if len(errs) != 2 {
			t.Errorf("expected 2 errors (unannotated field + stale directive), got %d: %v", len(errs), errs)
		}
	})

	t.Run("empty_unknown_and_forbidden_reasons", func(t *testing.T) {
		src := `package testpkg
import "github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"

type sample struct {
	//ekuma:retention-policy
	a []*heap.Object
	//ekuma:retention-policy-extra bounded
	b []*heap.Object
	//ekuma:retention-policy TODO shrink later
	c []*heap.Object
	//ekuma:retention-policy temporary cache
	d []*heap.Object
	//ekuma:retention-policy kept for convenience
	e []*heap.Object
}
`
		pkg := typecheck(t, src)
		errs := checkRetentionPackages([]checkedPackage{pkg}, nil)
		// Each of the 5 fields fails both directive syntax and missing-policy check (10 total).
		if len(errs) != 10 {
			t.Errorf("expected 10 errors (5 syntax + 5 unannotated fields), got %d: %v", len(errs), errs)
		}
	})

	t.Run("stale_directive_on_non_retaining_field", func(t *testing.T) {
		src := `package testpkg
type sample struct {
	//ekuma:retention-policy no longer holds objects
	ids []int
}
`
		pkg := typecheck(t, src)
		errs := checkRetentionPackages([]checkedPackage{pkg}, nil)
		if len(errs) != 1 || !strings.Contains(errs[0], "stale or misattached") {
			t.Errorf("expected 1 stale directive error, got %v", errs)
		}
	})

	t.Run("automatic_exemption_of_safe_primitives", func(t *testing.T) {
		src := `package testpkg
import (
	"weak"

	"github.com/hajimehoshi/ekuma/internal/cache"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

type sample struct {
	weakPtr    weak.Pointer[heap.Object]
	weakSlice  []weak.Pointer[heap.Object]
	weakMap    map[string]weak.Pointer[heap.FuncProto]
	peakMap    poll.PeakMap[string, *heap.Object]
	shiftQueue poll.ShiftQueue[heap.Value]
	weakMRU    cache.WeakMRU[heap.Shape]
	mruSlice   []*cache.WeakMRU[heap.Object]
}
`
		pkg := typecheck(t, src)
		errs := checkRetentionPackages([]checkedPackage{pkg}, nil)
		if len(errs) != 0 {
			t.Errorf("expected 0 errors for safe primitives, got %v", errs)
		}
	})

	t.Run("fixed_size_arrays", func(t *testing.T) {
		src := `package testpkg
import "github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"

type entry struct {
	obj *heap.Object
}

type sample struct {
	//ekuma:retention-policy fixed-size cache evicted on epoch change
	annotated [4]entry
	unannotated [4]*heap.Object
	zeroLen [0]*heap.Object
	plain [8]int
}
`
		pkg := typecheck(t, src)
		errs := checkRetentionPackages([]checkedPackage{pkg}, nil)
		if len(errs) != 1 || !strings.Contains(errs[0], "sample.unannotated") {
			t.Errorf("expected 1 error for sample.unannotated, got %v", errs)
		}
	})

	t.Run("pointer_containers", func(t *testing.T) {
		src := `package testpkg
import (
	"weak"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

type entry struct {
	s *heap.Shape
}

type sample struct {
	//ekuma:retention-policy cleared on boundary exit
	annotatedArr *[4]entry
	unannotatedArr *[4]entry
	unannotatedSlice *[]*heap.Object
	unannotatedMap *map[string]*heap.Object
	safePeakMap *poll.PeakMap[string, *heap.Object]
	safeWeak *weak.Pointer[heap.Object]
	plainPtr *entry
	plainArr *[4]int
}
`
		pkg := typecheck(t, src)
		errs := checkRetentionPackages([]checkedPackage{pkg}, nil)
		if len(errs) != 3 {
			t.Errorf("expected 3 errors for unannotated pointer containers, got %d: %v", len(errs), errs)
		}
		for _, want := range []string{"sample.unannotatedArr", "sample.unannotatedSlice", "sample.unannotatedMap"} {
			found := false
			for _, msg := range errs {
				if strings.Contains(msg, want) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("expected error mentioning %s, got %v", want, errs)
			}
		}
	})

	t.Run("cycle_guard_terminates", func(t *testing.T) {
		src := `package testpkg
import "github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"

type node struct {
	next *node
	obj  *heap.Object
}

type plainNode struct {
	next *plainNode
	id   int
}

type sample struct {
	//ekuma:retention-policy bounded tree
	nodes []*node
	plain []*plainNode
}
`
		pkg := typecheck(t, src)
		errs := checkRetentionPackages([]checkedPackage{pkg}, nil)
		if len(errs) != 0 {
			t.Errorf("expected 0 errors, got %v", errs)
		}
	})
}

func sameExpr(a, b ast.Expr) bool {
	a, b = ast.Unparen(a), ast.Unparen(b)
	switch x := a.(type) {
	case *ast.Ident:
		y, ok := b.(*ast.Ident)
		return ok && x.Name == y.Name
	case *ast.SelectorExpr:
		y, ok := b.(*ast.SelectorExpr)
		return ok && x.Sel.Name == y.Sel.Name && sameExpr(x.X, y.X)
	case *ast.IndexExpr:
		y, ok := b.(*ast.IndexExpr)
		return ok && sameExpr(x.X, y.X) && sameExpr(x.Index, y.Index)
	case *ast.StarExpr:
		y, ok := b.(*ast.StarExpr)
		return ok && sameExpr(x.X, y.X)
	default:
		return false
	}
}

func isConstZeroExpr(e ast.Expr, info *types.Info) bool {
	e = ast.Unparen(e)
	if tv, ok := info.Types[e]; ok && tv.Value != nil {
		if v, exact := constant.Int64Val(tv.Value); exact && v == 0 {
			return true
		}
	}
	lit, ok := e.(*ast.BasicLit)
	return ok && lit.Kind == token.INT && lit.Value == "0"
}

func isZeroReslice(se *ast.SliceExpr, info *types.Info) bool {
	if se == nil || se.High == nil {
		return false
	}
	if se.Low != nil && !isConstZeroExpr(se.Low, info) {
		return false
	}
	return isConstZeroExpr(se.High, info)
}

func stmtClearsSlice(stmt ast.Stmt, target ast.Expr, info *types.Info) bool {
	es, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := ast.Unparen(es.X).(*ast.CallExpr)
	if !ok {
		return false
	}
	switch fn := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		if len(call.Args) != 1 {
			return false
		}
		if b, ok := info.Uses[fn].(*types.Builtin); ok && b.Name() == "clear" {
			return sameExpr(call.Args[0], target)
		}
	case *ast.SelectorExpr:
		if len(call.Args) != 2 {
			return false
		}
		if f, ok := info.Uses[fn.Sel].(*types.Func); ok && f.Pkg() != nil && f.Pkg().Path() == modulePath+"/internal/poll" && f.Name() == "Clear" {
			return sameExpr(call.Args[1], target)
		}
	}
	return false
}

func formatExpr(fset *token.FileSet, e ast.Expr) string {
	var b strings.Builder
	_ = printer.Fprint(&b, fset, e)
	return b.String()
}

func checkSliceResetClearsRefs(pkgs []checkedPackage) []string {
	var errs []string
	const runtimePrefix = modulePath + "/internal/runtime/"
	for _, p := range pkgs {
		if p.path != modulePath+"/internal/runtime" && !strings.HasPrefix(p.path, runtimePrefix) {
			continue
		}
		for _, file := range p.files {
			fname := p.fset.Position(file.Pos()).Filename
			if strings.HasSuffix(fname, "_test.go") || strings.HasSuffix(fname, "_validate.go") {
				continue
			}
			checkStmts := func(stmts []ast.Stmt) {
				for i, stmt := range stmts {
					as, ok := stmt.(*ast.AssignStmt)
					if !ok || as.Tok != token.ASSIGN || len(as.Lhs) != len(as.Rhs) {
						continue
					}
					for k := range as.Lhs {
						se, ok := ast.Unparen(as.Rhs[k]).(*ast.SliceExpr)
						if !ok || !isZeroReslice(se, &p.info) {
							continue
						}
						if !sameExpr(as.Lhs[k], se.X) {
							continue
						}
						typ := p.info.TypeOf(se.X)
						if typ == nil {
							continue
						}
						sl, ok := types.Unalias(typ).Underlying().(*types.Slice)
						if !ok || !containsWatchedStrongRef(sl.Elem(), map[types.Type]bool{}) {
							continue
						}
						if i > 0 && stmtClearsSlice(stmts[i-1], as.Lhs[k], &p.info) {
							continue
						}
						exprStr := formatExpr(p.fset, as.Lhs[k])
						errs = append(errs, fmt.Sprintf(
							"%v: %s = %s[:0] resets a slice holding strong references to watched runtime objects without clearing spare capacity; call clear(%s) or poll.Clear(..., %s) immediately before",
							p.fset.Position(as.Pos()),
							exprStr,
							exprStr,
							exprStr,
							exprStr,
						))
					}
				}
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.BlockStmt:
					checkStmts(node.List)
				case *ast.CaseClause:
					checkStmts(node.Body)
				case *ast.CommClause:
					checkStmts(node.Body)
				}
				return true
			})
		}
	}
	return errs
}

// TestRuntimeSliceResetClearsRefs verifies that no non-test, non-validate file under
// internal/runtime/... resets a slice holding strong references to watched runtime objects via
// x = x[:0] (or x = x[:0:...]) without clearing x immediately prior via clear(x) or poll.Clear.
func TestRuntimeSliceResetClearsRefs(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		for _, msg := range checkSliceResetClearsRefs(prog.pkgs) {
			t.Error(msg)
		}
	})
}

// TestRuntimeSliceResetClearsRefsUnit verifies slice-reset detection for cleared, uncleared,
// three-index, poll.Clear, and non-retaining slices.
func TestRuntimeSliceResetClearsRefsUnit(t *testing.T) {
	t.Parallel()

	typecheck := func(t *testing.T, src string) checkedPackage {
		t.Helper()
		fset := token.NewFileSet()
		stubPkgs := map[string]string{
			modulePath + "/internal/poll": `package poll
type Poller interface{}
func Clear[S ~[]E, E any](p Poller, s S) {}
`,
			storagePath: `package heap
type Object struct{}
type Value struct{ o *Object }
`,
		}
		checked := map[string]*types.Package{}
		imp := retentionStubImporter(func(path string) (*types.Package, error) {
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
			cfg := types.Config{}
			p, err := cfg.Check(path, fset, []*ast.File{f}, nil)
			if err != nil {
				return nil, err
			}
			checked[path] = p
			return p, nil
		})
		file, err := parser.ParseFile(fset, "sample.go", src, 0)
		if err != nil {
			t.Fatalf("parse failed: %v", err)
		}
		info := types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Instances:  map[*ast.Ident]types.Instance{},
		}
		cfg := types.Config{
			Importer: imp,
		}
		pkgPath := modulePath + "/internal/runtime/testpkg"
		pkg, err := cfg.Check(pkgPath, fset, []*ast.File{file}, &info)
		if err != nil {
			t.Fatalf("typecheck failed: %v", err)
		}
		return checkedPackage{
			path:  pkgPath,
			pkg:   pkg,
			fset:  fset,
			files: []*ast.File{file},
			info:  info,
		}
	}

	src := `package testpkg
import (
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)

type holder struct {
	objs []*heap.Object
	vals []heap.Value
	ints []int
}

func f(p poll.Poller, h *holder) {
	// Cleared with builtin clear: allowed.
	clear(h.objs)
	h.objs = h.objs[:0]

	// Cleared with poll.Clear: allowed.
	poll.Clear(p, h.vals)
	h.vals = h.vals[:0]

	// Non-retaining element type: allowed without clear.
	h.ints = h.ints[:0]

	// Uncleared two-index reset: flagged.
	h.objs = h.objs[:0]

	// Uncleared three-index reset: flagged.
	h.vals = h.vals[:0:cap(h.vals)]
}
`
	pkg := typecheck(t, src)
	errs := checkSliceResetClearsRefs([]checkedPackage{pkg})
	if len(errs) != 2 {
		t.Fatalf("expected 2 errors for uncleared resets, got %d: %v", len(errs), errs)
	}
	if !strings.Contains(errs[0], "h.objs = h.objs[:0]") || !strings.Contains(errs[1], "h.vals = h.vals[:0]") {
		t.Errorf("unexpected error messages: %v", errs)
	}
}

func findCheckedPackage(pkgs []checkedPackage, path string) *checkedPackage {
	for i := range pkgs {
		if pkgs[i].path == path {
			return &pkgs[i]
		}
	}
	return nil
}

func findMethodDecl(pkg *checkedPackage, recvName, methodName string) *ast.FuncDecl {
	for _, file := range pkg.files {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) != 1 || fd.Name.Name != methodName {
				continue
			}
			t := pkg.info.TypeOf(fd.Recv.List[0].Type)
			if ptr, ok := t.(*types.Pointer); ok {
				t = ptr.Elem()
			}
			if named, ok := t.(*types.Named); ok && named.Obj().Name() == recvName {
				return fd
			}
		}
	}
	return nil
}

// TestCacheableObjectClassExhaustive verifies that (*RealmPart).isCacheableObject explicitly
// handles every ObjectClass constant declared in internal/runtime/internal/heap and has a
// defensive default clause.
func TestCacheableObjectClassExhaustive(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		heapPkg := findCheckedPackage(prog.pkgs, storagePath)
		if heapPkg == nil {
			t.Fatalf("package %s not found", storagePath)
		}
		classObj := heapPkg.pkg.Scope().Lookup("class")
		if classObj == nil {
			t.Fatalf("type class not found in %s", storagePath)
		}
		classType := classObj.Type()

		var allClasses []*types.Const
		for _, name := range heapPkg.pkg.Scope().Names() {
			c, ok := heapPkg.pkg.Scope().Lookup(name).(*types.Const)
			if ok && types.Identical(c.Type(), classType) {
				allClasses = append(allClasses, c)
			}
		}
		if len(allClasses) == 0 {
			t.Fatalf("no class constants found in %s", storagePath)
		}

		fn := findMethodDecl(heapPkg, "RealmPart", "isCacheableObject")
		if fn == nil || fn.Body == nil {
			t.Fatalf("(*RealmPart).isCacheableObject not found in %s", storagePath)
		}

		var sw *ast.SwitchStmt
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if sw != nil {
				return false
			}
			s, ok := n.(*ast.SwitchStmt)
			if !ok || s.Tag == nil {
				return true
			}
			if tagType := heapPkg.info.TypeOf(s.Tag); tagType != nil && types.Identical(tagType, classType) {
				sw = s
				return false
			}
			return true
		})
		if sw == nil {
			t.Fatalf("(*RealmPart).isCacheableObject has no switch on object class")
		}

		handled := map[*types.Const]bool{}
		hasDefault := false
		for _, stmt := range sw.Body.List {
			cc, ok := stmt.(*ast.CaseClause)
			if !ok {
				continue
			}
			if len(cc.List) == 0 {
				hasDefault = true
				continue
			}
			for _, expr := range cc.List {
				id, ok := ast.Unparen(expr).(*ast.Ident)
				if !ok {
					continue
				}
				if c, ok := heapPkg.info.Uses[id].(*types.Const); ok && types.Identical(c.Type(), classType) {
					handled[c] = true
				}
			}
		}
		if !hasDefault {
			t.Error("(*RealmPart).isCacheableObject switch on object class must include a default clause")
		}
		for _, c := range allClasses {
			if !handled[c] {
				t.Errorf("(*RealmPart).isCacheableObject does not handle object class %s", c.Name())
			}
		}
	})
}

var funcProtoCacheTypeNames = map[string]bool{
	"PropCache":        true,
	"GlobalCache":      true,
	"LeafInfo":         true,
	"simpleCtor":       true,
	"forwardCtor":      true,
	"simpleNewWrapper": true,
	"classFieldCaches": true,
}

func typeReferencesFuncProtoCache(typ types.Type, visited map[types.Type]bool) bool {
	if typ == nil {
		return false
	}
	typ = types.Unalias(typ)
	if visited[typ] {
		return false
	}
	switch t := typ.(type) {
	case *types.Named:
		obj := t.Origin().Obj()
		if obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == storagePath && funcProtoCacheTypeNames[obj.Name()] {
			return true
		}
		visited[t] = true
		if args := t.TypeArgs(); args != nil {
			for arg := range args.Types() {
				if typeReferencesFuncProtoCache(arg, visited) {
					return true
				}
			}
		}
		return false
	case *types.Pointer:
		visited[t] = true
		return typeReferencesFuncProtoCache(t.Elem(), visited)
	case *types.Slice:
		visited[t] = true
		return typeReferencesFuncProtoCache(t.Elem(), visited)
	case *types.Array:
		visited[t] = true
		return typeReferencesFuncProtoCache(t.Elem(), visited)
	case *types.Map:
		visited[t] = true
		return typeReferencesFuncProtoCache(t.Key(), visited) || typeReferencesFuncProtoCache(t.Elem(), visited)
	case *types.Struct:
		visited[t] = true
		for f := range t.Fields() {
			if typeReferencesFuncProtoCache(f.Type(), visited) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func selectedFieldsInFunc(pkg *checkedPackage, fn *ast.FuncDecl) map[types.Object]bool {
	refs := map[types.Object]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if s := pkg.info.Selections[sel]; s != nil && s.Kind() == types.FieldVal {
			refs[s.Obj()] = true
		}
		return true
	})
	return refs
}

// TestFuncProtoCacheFieldsPruned verifies that every inline-cache or shortcut field on
// heap.FuncProto is referenced in both (*FuncProto).PruneInlineCaches and
// (*FuncProto).ClearInlineCaches.
func TestFuncProtoCacheFieldsPruned(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		heapPkg := findCheckedPackage(prog.pkgs, storagePath)
		if heapPkg == nil {
			t.Fatalf("package %s not found", storagePath)
		}
		fpObj := heapPkg.pkg.Scope().Lookup("FuncProto")
		if fpObj == nil {
			t.Fatalf("type FuncProto not found in %s", storagePath)
		}
		fpStruct, ok := fpObj.Type().Underlying().(*types.Struct)
		if !ok {
			t.Fatalf("FuncProto is not a struct")
		}
		pruneFn := findMethodDecl(heapPkg, "FuncProto", "PruneInlineCaches")
		if pruneFn == nil || pruneFn.Body == nil {
			t.Fatalf("(*FuncProto).PruneInlineCaches not found in %s", storagePath)
		}
		clearFn := findMethodDecl(heapPkg, "FuncProto", "ClearInlineCaches")
		if clearFn == nil || clearFn.Body == nil {
			t.Fatalf("(*FuncProto).ClearInlineCaches not found in %s", storagePath)
		}

		pruneRefs := selectedFieldsInFunc(heapPkg, pruneFn)
		clearRefs := selectedFieldsInFunc(heapPkg, clearFn)

		checkedCount := 0
		for f := range fpStruct.Fields() {
			if !typeReferencesFuncProtoCache(f.Type(), map[types.Type]bool{}) {
				continue
			}
			checkedCount++
			if !pruneRefs[f] {
				t.Errorf("FuncProto.%s (%s) is not referenced in (*FuncProto).PruneInlineCaches", f.Name(), f.Type())
			}
			if !clearRefs[f] {
				t.Errorf("FuncProto.%s (%s) is not referenced in (*FuncProto).ClearInlineCaches", f.Name(), f.Type())
			}
		}
		if checkedCount == 0 {
			t.Fatal("expected at least one cache/shortcut field on FuncProto")
		}
	})
}

// stateTypeMayHoldCrossRealmRef reports whether typ is an interface (such as any), a function
// type, or contains a strong reference to a watched runtime object/realm/value type.
func stateTypeMayHoldCrossRealmRef(typ types.Type, visited map[types.Type]bool) bool {
	if typ == nil {
		return false
	}
	typ = types.Unalias(typ)
	if visited[typ] {
		return false
	}
	switch t := typ.(type) {
	case *types.Basic:
		return false
	case *types.Interface, *types.Signature:
		return true
	case *types.Named:
		if key, ok := retentionKeyOf(t); ok {
			if weakRetentionContainers[key] {
				return false
			}
			if watchedRetentionTypes[key] {
				return true
			}
		}
		visited[t] = true
		return stateTypeMayHoldCrossRealmRef(t.Underlying(), visited)
	case *types.Pointer:
		visited[t] = true
		return stateTypeMayHoldCrossRealmRef(t.Elem(), visited)
	case *types.Slice:
		visited[t] = true
		return stateTypeMayHoldCrossRealmRef(t.Elem(), visited)
	case *types.Array:
		visited[t] = true
		return stateTypeMayHoldCrossRealmRef(t.Elem(), visited)
	case *types.Map:
		visited[t] = true
		return stateTypeMayHoldCrossRealmRef(t.Key(), visited) || stateTypeMayHoldCrossRealmRef(t.Elem(), visited)
	case *types.Chan:
		visited[t] = true
		return stateTypeMayHoldCrossRealmRef(t.Elem(), visited)
	case *types.Struct:
		visited[t] = true
		for f := range t.Fields() {
			if stateTypeMayHoldCrossRealmRef(f.Type(), visited) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// TestStatefulNativeCrossRealmClassification verifies that every non-test call to a same-realm
// stateful native constructor whose state argument may hold JS values, objects, realms,
// interfaces, or Go closures either uses NewCrossRealmNativeWithState /
// RealmNewCrossRealmNativeWithState or is explicitly allowlisted as realm-local/realm-neutral.
func TestStatefulNativeCrossRealmClassification(t *testing.T) {
	t.Parallel()
	const (
		valuePath   = modulePath + "/internal/runtime/value"
		builtinPath = modulePath + "/internal/builtin"
		intlPath    = modulePath + "/internal/builtin/intl"
	)

	// stateArgIndex maps each checked stateful native constructor to the 0-based index of its
	// state parameter.
	stateArgIndex := map[retentionTypeKey]int{
		{pkgPath: storagePath, name: "RealmNewNativeWithState"}:              4,
		{pkgPath: storagePath, name: "RealmNewNativeWithProtoAndState"}:      5,
		{pkgPath: storagePath, name: "NewDeferredNativeAccessor"}:            3,
		{pkgPath: enginePath, name: "NewNativeWithState"}:                    3,
		{pkgPath: enginePath, name: "NewNativeConstructorWithState"}:         3,
		{pkgPath: enginePath, name: "NewNativeConstructorWithProtoAndState"}: 4,
		{pkgPath: valuePath, name: "NewDeferredNativeAccessor"}:              3,
		{pkgPath: builtinPath, name: "methodWithState"}:                      5,
		{pkgPath: builtinPath, name: "getterWithState"}:                      5,
		{pkgPath: builtinPath, name: "lazyConstructorWithState"}:             5,
		{pkgPath: builtinPath, name: "lazyConstructorWithProtoAndState"}:     6,
	}

	// forwardingWrappers are internal wrappers that forward an opaque state parameter to a
	// lower-level stateful native constructor; their callers are checked directly above.
	forwardingWrappers := map[retentionTypeKey]bool{
		{pkgPath: storagePath, name: "materializeAccessor"}:                  true,
		{pkgPath: enginePath, name: "NewNativeWithState"}:                    true,
		{pkgPath: enginePath, name: "NewNativeConstructorWithState"}:         true,
		{pkgPath: enginePath, name: "NewNativeConstructorWithProtoAndState"}: true,
		{pkgPath: valuePath, name: "NewDeferredNativeAccessor"}:              true,
		{pkgPath: builtinPath, name: "methodWithState"}:                      true,
		{pkgPath: builtinPath, name: "getterWithState"}:                      true,
		{pkgPath: builtinPath, name: "lazyConstructorWithState"}:             true,
		{pkgPath: builtinPath, name: "lazyConstructorWithProtoAndState"}:     true,
	}

	// allowlistedCallers are call sites whose state is statically known to stay realm-neutral
	// or strictly within the function's own creation realm.
	allowlistedCallers := map[retentionTypeKey]string{
		{pkgPath: enginePath, name: "makeAutoAccessor"}:     "ClassPrivateName backing symbol has nil shape realm",
		{pkgPath: builtinPath, name: "initDate"}:            "package-level static dateGetterSpecs table of pure float64 functions",
		{pkgPath: builtinPath, name: "<init>"}:              "package-level static legacyStatics table of pure span functions",
		{pkgPath: builtinPath, name: "initIteratorHelpers"}: "immutable shared string tag for Iterator.prototype[Symbol.toStringTag]",
		{pkgPath: builtinPath, name: "initJSON"}:            "realm-local JSON.parse/stringify scratch state cleared after each call",
		{pkgPath: intlPath, name: "collatorCompareGetter"}:  "realm-local Intl.Collator bound compare function",
		{pkgPath: intlPath, name: "dateTimeFormatFormat"}:   "realm-local Intl.DateTimeFormat bound format function",
		{pkgPath: intlPath, name: "numberFormatFormat"}:     "realm-local Intl.NumberFormat bound format function",
		{pkgPath: intlPath, name: "InitStringLocale"}:       "realm-local String.prototype locale method state",
	}

	checkAllPrograms(t, func(t *testing.T, prog *program) {
		usedAllowlist := map[retentionTypeKey]bool{}
		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				fname := p.fset.Position(file.Pos()).Filename
				if strings.HasSuffix(fname, "_test.go") {
					continue
				}
				inspectCalls := func(enclosingName string, node ast.Node) {
					enclosingKey := retentionTypeKey{
						pkgPath: p.path,
						name:    enclosingName,
					}
					if forwardingWrappers[enclosingKey] {
						return
					}
					ast.Inspect(node, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						var callee *types.Func
						switch fn := ast.Unparen(call.Fun).(type) {
						case *ast.Ident:
							callee, _ = p.info.Uses[fn].(*types.Func)
						case *ast.SelectorExpr:
							callee, _ = p.info.Uses[fn.Sel].(*types.Func)
						}
						if callee == nil || callee.Pkg() == nil {
							return true
						}
						calleeKey := retentionTypeKey{
							pkgPath: callee.Pkg().Path(),
							name:    callee.Name(),
						}
						argIdx, checked := stateArgIndex[calleeKey]
						if !checked || argIdx >= len(call.Args) {
							return true
						}
						stateType := p.info.TypeOf(call.Args[argIdx])
						if !stateTypeMayHoldCrossRealmRef(stateType, map[types.Type]bool{}) {
							return true
						}
						if _, allowed := allowlistedCallers[enclosingKey]; allowed {
							usedAllowlist[enclosingKey] = true
							return true
						}
						t.Errorf("%v: %s passes state of type %s to %s; use NewCrossRealmNativeWithState / RealmNewCrossRealmNativeWithState or justify in allowlistedCallers",
							p.fset.Position(call.Pos()),
							enclosingName,
							types.TypeString(stateType, func(pkg *types.Package) string { return pkg.Name() }),
							callee.Name(),
						)
						return true
					})
				}
				for _, decl := range file.Decls {
					switch d := decl.(type) {
					case *ast.FuncDecl:
						if d.Body != nil {
							inspectCalls(d.Name.Name, d.Body)
						}
					case *ast.GenDecl:
						if d.Tok == token.VAR {
							inspectCalls("<init>", d)
						}
					}
				}
			}
		}
		for k := range allowlistedCallers {
			if !usedAllowlist[k] {
				t.Errorf("stale allowlistedCallers entry %s.%s in TestStatefulNativeCrossRealmClassification", k.pkgPath, k.name)
			}
		}
	})
}

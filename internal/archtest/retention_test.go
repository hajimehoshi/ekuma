// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"fmt"
	"go/ast"
	"go/parser"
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
	{pkgPath: modulePath + "/internal/cache", name: "WeakMRU"}:   true,
	{pkgPath: enginePath, name: "weakWatcherList"}:               true,
	{pkgPath: enginePath, name: "cleanupChannel"}:                true,
}

var weakRetentionContainers = map[retentionTypeKey]bool{
	{pkgPath: "weak", name: "Pointer"}:                         true,
	{pkgPath: modulePath + "/internal/cache", name: "WeakMRU"}: true,
	{pkgPath: enginePath, name: "weakWatcherList"}:             true,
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

// isStrongRetainingContainer reports whether fieldType is a map or slice (not an automatically
// exempt safe container primitive) whose keys or elements strongly retain a watched runtime type.
func isStrongRetainingContainer(fieldType types.Type) bool {
	if fieldType == nil || isSafeRetentionContainer(fieldType) {
		return false
	}
	switch u := types.Unalias(fieldType).Underlying().(type) {
	case *types.Slice:
		return containsWatchedStrongRef(u.Elem(), map[types.Type]bool{})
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

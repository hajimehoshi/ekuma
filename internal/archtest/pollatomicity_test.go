// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"
)

type watchedTypeSpec struct {
	pkgPath string
	name    string
}

var pollAtomicityWatchedTypes = []watchedTypeSpec{
	{
		pkgPath: storagePath,
		name:    "WeakTable",
	},
	{
		pkgPath: storagePath,
		name:    "weakTableKeys",
	},
	{
		pkgPath: storagePath,
		name:    "weakPrims",
	},
	{
		pkgPath: storagePath,
		name:    "weakEntries",
	},
	{
		pkgPath: enginePath,
		name:    "FinalizationRegistry",
	},
	{
		pkgPath: enginePath,
		name:    "finalizationQueue",
	},
	{
		pkgPath: enginePath,
		name:    "dedupCleanupTable",
	},
	{
		pkgPath: enginePath,
		name:    "asyncWaiters",
	},
}

var pollAtomicityWatchedFuncs = []watchedTypeSpec{
	{
		pkgPath: storagePath,
		name:    "RealmMaterialize",
	},
	{
		pkgPath: storagePath,
		name:    "realmMaterialize",
	},
}

// TestPollAtomicityBoundary enforces Prepare/Commit separation on GC/cleanup-coupled and
// shared-state mutation types so mid-operation poll interrupts cannot leave torn state.
func TestPollAtomicityBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		pkgByPath := map[string]*checkedPackage{}
		for i := range prog.pkgs {
			pkgByPath[prog.pkgs[i].path] = &prog.pkgs[i]
		}

		pollPkg := pkgByPath[modulePath+"/internal/poll"]
		if pollPkg == nil {
			t.Fatal("missing internal/poll package")
		}
		heapPkg := pkgByPath[storagePath]
		if heapPkg == nil {
			t.Fatal("missing internal/runtime/internal/heap package")
		}

		var runtimePkg *types.Package
		for _, p := range prog.pkgs {
			for _, imp := range p.pkg.Imports() {
				if imp.Path() == "runtime" {
					runtimePkg = imp
					break
				}
			}
			if runtimePkg != nil {
				break
			}
		}

		watchedTypes := map[watchedTypeSpec]bool{}
		for _, spec := range pollAtomicityWatchedTypes {
			watchedTypes[spec] = true
		}
		watchedFuncs := map[watchedTypeSpec]bool{}
		for _, spec := range pollAtomicityWatchedFuncs {
			watchedFuncs[spec] = true
		}

		seenTypes := map[watchedTypeSpec]bool{}
		seenFuncs := map[watchedTypeSpec]bool{}

		for _, pkgPath := range []string{storagePath, enginePath} {
			p := pkgByPath[pkgPath]
			if p == nil {
				t.Fatalf("missing package %s", pkgPath)
			}
			cfg := newPollAtomicityConfig(p, pollPkg.pkg, heapPkg.pkg, runtimePkg)
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					sig := fobj.Type().(*types.Signature)
					var matched bool
					if recv := sig.Recv(); recv != nil {
						if named := namedType(recv.Type()); named != nil {
							spec := watchedTypeSpec{
								pkgPath: pkgPath,
								name:    named.Obj().Name(),
							}
							if watchedTypes[spec] {
								seenTypes[spec] = true
								matched = true
							}
						}
					} else {
						spec := watchedTypeSpec{
							pkgPath: pkgPath,
							name:    fobj.Name(),
						}
						if watchedFuncs[spec] {
							seenFuncs[spec] = true
							matched = true
						}
					}
					if !matched {
						continue
					}
					for _, violation := range cfg.analyzeFunc(fn, fobj) {
						t.Errorf("%s: %s: %s", violation.pos, shortOwner(p, fn), violation.msg)
					}
				}
			}
		}

		for _, spec := range pollAtomicityWatchedTypes {
			if !seenTypes[spec] {
				t.Errorf("watched type %s.%s has no analyzed methods", spec.pkgPath, spec.name)
			}
		}
		for _, spec := range pollAtomicityWatchedFuncs {
			if !seenFuncs[spec] {
				t.Errorf("watched function %s.%s not found", spec.pkgPath, spec.name)
			}
		}
	})
}

type pollAtomicityViolation struct {
	pos token.Position
	msg string
}

type pollAtomicityConfig struct {
	fset           *token.FileSet
	info           *types.Info
	pkg            *types.Package
	pollPkg        *types.Package
	heapPkg        *types.Package
	pollerType     *types.TypeName
	modeType       *types.TypeName
	noopType       *types.TypeName
	boundedObj     types.Object
	pollFuncType   *types.TypeName
	peakMapType    *types.TypeName
	shiftQueueType *types.TypeName
	heapPollerType *types.TypeName
	cleanupType    *types.TypeName

	samePkgDecls  map[*types.Func]*ast.FuncDecl
	pollCache     map[*types.Func]bool
	pollVisiting  map[*types.Func]bool
	mutCache      map[*types.Func]bool
	mutVisiting   map[*types.Func]bool
	paramMutCache map[paramMutKey]bool
	paramVisiting map[paramMutKey]bool
}

type paramMutKey struct {
	fn  *types.Func
	idx int
}

func newPollAtomicityConfig(p *checkedPackage, pollPkg, heapPkg, runtimePkg *types.Package) *pollAtomicityConfig {
	cfg := &pollAtomicityConfig{
		fset:          p.fset,
		info:          &p.info,
		pkg:           p.pkg,
		pollPkg:       pollPkg,
		heapPkg:       heapPkg,
		samePkgDecls:  map[*types.Func]*ast.FuncDecl{},
		pollCache:     map[*types.Func]bool{},
		pollVisiting:  map[*types.Func]bool{},
		mutCache:      map[*types.Func]bool{},
		mutVisiting:   map[*types.Func]bool{},
		paramMutCache: map[paramMutKey]bool{},
		paramVisiting: map[paramMutKey]bool{},
	}
	if pollPkg != nil {
		scope := pollPkg.Scope()
		cfg.pollerType, _ = scope.Lookup("Poller").(*types.TypeName)
		cfg.modeType, _ = scope.Lookup("Mode").(*types.TypeName)
		cfg.noopType, _ = scope.Lookup("Noop").(*types.TypeName)
		cfg.boundedObj = scope.Lookup("Bounded")
		cfg.pollFuncType, _ = scope.Lookup("Func").(*types.TypeName)
		cfg.peakMapType, _ = scope.Lookup("PeakMap").(*types.TypeName)
		cfg.shiftQueueType, _ = scope.Lookup("ShiftQueue").(*types.TypeName)
	}
	if heapPkg != nil {
		cfg.heapPollerType, _ = heapPkg.Scope().Lookup("Poller").(*types.TypeName)
	}
	if runtimePkg != nil {
		cfg.cleanupType, _ = runtimePkg.Scope().Lookup("Cleanup").(*types.TypeName)
	}
	for _, file := range p.files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if fobj, ok := p.info.Defs[fn.Name].(*types.Func); ok {
				cfg.samePkgDecls[fobj] = fn
			}
		}
	}
	return cfg
}

type atomPhase int

const (
	phaseClean atomPhase = iota
	phaseMutated
	phasePolledAfterMutate
)

type atomState struct {
	phase      atomPhase
	firstMut   token.Pos
	firstPoll  token.Pos
	terminated bool
}

func joinAtomState(a, b atomState) atomState {
	if a.terminated {
		return b
	}
	if b.terminated {
		return a
	}
	if b.phase > a.phase {
		return b
	}
	return a
}

type funcAtomAnalyzer struct {
	cfg            *pollAtomicityConfig
	fn             *ast.FuncDecl
	fobj           *types.Func
	returnsCleanup bool
	watchedVars    map[*types.Var]bool
	loopBreaks     []atomState
	violations     []pollAtomicityViolation
	reported       map[token.Pos]bool
}

func (cfg *pollAtomicityConfig) analyzeFunc(fn *ast.FuncDecl, fobj *types.Func) []pollAtomicityViolation {
	sig := fobj.Type().(*types.Signature)
	a := &funcAtomAnalyzer{
		cfg:            cfg,
		fn:             fn,
		fobj:           fobj,
		returnsCleanup: cfg.sigReturnsCleanup(sig),
		watchedVars:    map[*types.Var]bool{},
		reported:       map[token.Pos]bool{},
	}
	if recv := sig.Recv(); recv != nil {
		a.watchedVars[recv] = true
	}
	for param := range sig.Params().Variables() {
		if cfg.isWatchedParam(sig.Recv() != nil, param.Type()) {
			a.watchedVars[param] = true
		}
	}
	a.analyzeBlock(fn.Body, atomState{})
	return a.violations
}

func (cfg *pollAtomicityConfig) isWatchedParam(hasRecv bool, typ types.Type) bool {
	if cfg.isPeakMapOrShiftQueue(typ) {
		return true
	}
	if hasRecv {
		return false
	}
	// For standalone watched functions (such as RealmMaterialize), track pointer-to-struct
	// target parameters other than pollers and realms.
	ptr, ok := types.Unalias(typ).(*types.Pointer)
	if !ok {
		return false
	}
	named := namedType(ptr.Elem())
	if named == nil {
		return false
	}
	if cfg.heapPollerType != nil && named.Obj() == cfg.heapPollerType {
		return false
	}
	if named.Obj().Name() == "RealmPart" {
		return false
	}
	_, isStruct := named.Underlying().(*types.Struct)
	return isStruct
}

func (cfg *pollAtomicityConfig) isPeakMapOrShiftQueue(typ types.Type) bool {
	named := namedType(typ)
	if named == nil {
		return false
	}
	obj := named.Obj()
	return (cfg.peakMapType != nil && obj == cfg.peakMapType) ||
		(cfg.shiftQueueType != nil && obj == cfg.shiftQueueType)
}

func (cfg *pollAtomicityConfig) sigReturnsCleanup(sig *types.Signature) bool {
	if cfg.cleanupType == nil {
		return false
	}
	for v := range sig.Results().Variables() {
		if cfg.containsCleanupType(v.Type()) {
			return true
		}
	}
	return false
}

func (cfg *pollAtomicityConfig) containsCleanupType(typ types.Type) bool {
	typ = types.Unalias(typ)
	switch t := typ.(type) {
	case *types.Named:
		return t.Origin().Obj() == cfg.cleanupType
	case *types.Pointer:
		return cfg.containsCleanupType(t.Elem())
	case *types.Slice:
		return cfg.containsCleanupType(t.Elem())
	}
	return false
}

func (a *funcAtomAnalyzer) report(pos token.Pos, msg string) {
	if a.reported[pos] {
		return
	}
	a.reported[pos] = true
	a.violations = append(a.violations, pollAtomicityViolation{
		pos: a.cfg.fset.Position(pos),
		msg: msg,
	})
}

func (a *funcAtomAnalyzer) onMutate(state atomState, pos token.Pos) atomState {
	switch state.phase {
	case phaseClean:
		state.phase = phaseMutated
		state.firstMut = pos
	case phasePolledAfterMutate:
		a.report(pos, fmt.Sprintf("state mutation after poll at %s following earlier mutation at %s (mutate -> poll -> mutate)",
			a.cfg.fset.Position(state.firstPoll), a.cfg.fset.Position(state.firstMut)))
	}
	return state
}

func (a *funcAtomAnalyzer) onPoll(state atomState, pos token.Pos) atomState {
	if state.phase == phaseMutated {
		if a.returnsCleanup {
			a.report(pos, fmt.Sprintf("poll-capable call after state mutation at %s in function returning runtime.Cleanup",
				a.cfg.fset.Position(state.firstMut)))
			return state
		}
		state.phase = phasePolledAfterMutate
		state.firstPoll = pos
	}
	return state
}

func (a *funcAtomAnalyzer) analyzeBlock(block *ast.BlockStmt, state atomState) atomState {
	if block == nil {
		return state
	}
	for _, stmt := range block.List {
		if state.terminated {
			break
		}
		state = a.analyzeStmt(stmt, state)
	}
	return state
}

func (a *funcAtomAnalyzer) analyzeStmt(stmt ast.Stmt, state atomState) atomState {
	if stmt == nil || state.terminated {
		return state
	}
	switch s := stmt.(type) {
	case *ast.BlockStmt:
		return a.analyzeBlock(s, state)
	case *ast.LabeledStmt:
		return a.analyzeStmt(s.Stmt, state)
	case *ast.ExprStmt:
		return a.analyzeExpr(s.X, state)
	case *ast.AssignStmt:
		for _, rhs := range s.Rhs {
			state = a.analyzeExpr(rhs, state)
		}
		a.recordAliases(s.Lhs, s.Rhs)
		for _, lhs := range s.Lhs {
			if a.isStateWriteTarget(lhs) {
				state = a.onMutate(state, lhs.Pos())
			}
		}
		return state
	case *ast.IncDecStmt:
		state = a.analyzeExpr(s.X, state)
		if a.isStateWriteTarget(s.X) {
			state = a.onMutate(state, s.Pos())
		}
		return state
	case *ast.DeclStmt:
		gen, ok := s.Decl.(*ast.GenDecl)
		if !ok {
			return state
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, val := range vs.Values {
				state = a.analyzeExpr(val, state)
			}
			if len(vs.Values) > 0 {
				var lhs []ast.Expr
				for _, name := range vs.Names {
					lhs = append(lhs, name)
				}
				a.recordAliases(lhs, vs.Values)
			}
		}
		return state
	case *ast.ReturnStmt:
		for _, res := range s.Results {
			state = a.analyzeExpr(res, state)
		}
		state.terminated = true
		return state
	case *ast.BranchStmt:
		if s.Tok == token.BREAK && len(a.loopBreaks) > 0 {
			top := len(a.loopBreaks) - 1
			a.loopBreaks[top] = joinAtomState(a.loopBreaks[top], state)
		}
		state.terminated = true
		return state
	case *ast.DeferStmt:
		if s.Call != nil {
			for _, arg := range s.Call.Args {
				state = a.analyzeExpr(arg, state)
			}
		}
		return state
	case *ast.IfStmt:
		if s.Init != nil {
			state = a.analyzeStmt(s.Init, state)
		}
		if s.Cond != nil {
			state = a.analyzeExpr(s.Cond, state)
		}
		thenState := a.analyzeBlock(s.Body, state)
		elseState := state
		if s.Else != nil {
			elseState = a.analyzeStmt(s.Else, state)
		}
		return joinAtomState(thenState, elseState)
	case *ast.SwitchStmt:
		if s.Init != nil {
			state = a.analyzeStmt(s.Init, state)
		}
		if s.Tag != nil {
			state = a.analyzeExpr(s.Tag, state)
		}
		return a.analyzeSwitchBody(s.Body, state)
	case *ast.TypeSwitchStmt:
		if s.Init != nil {
			state = a.analyzeStmt(s.Init, state)
		}
		if s.Assign != nil {
			state = a.analyzeStmt(s.Assign, state)
		}
		return a.analyzeSwitchBody(s.Body, state)
	case *ast.ForStmt:
		if s.Init != nil {
			state = a.analyzeStmt(s.Init, state)
		}
		if s.Cond != nil {
			state = a.analyzeExpr(s.Cond, state)
		}
		a.loopBreaks = append(a.loopBreaks, atomState{
			terminated: true,
		})
		bodyState := a.analyzeBlock(s.Body, state)
		if !bodyState.terminated && s.Post != nil {
			bodyState = a.analyzeStmt(s.Post, bodyState)
		}
		breakState := a.loopBreaks[len(a.loopBreaks)-1]
		a.loopBreaks = a.loopBreaks[:len(a.loopBreaks)-1]
		// Infinite loops (no Cond) only exit via break.
		if s.Cond == nil {
			return breakState
		}
		return joinAtomState(joinAtomState(state, bodyState), breakState)
	case *ast.RangeStmt:
		state = a.analyzeExpr(s.X, state)
		a.recordRangeAliases(s)
		a.loopBreaks = append(a.loopBreaks, atomState{
			terminated: true,
		})
		bodyState := a.analyzeBlock(s.Body, state)
		breakState := a.loopBreaks[len(a.loopBreaks)-1]
		a.loopBreaks = a.loopBreaks[:len(a.loopBreaks)-1]
		return joinAtomState(joinAtomState(state, bodyState), breakState)
	}
	return state
}

func (a *funcAtomAnalyzer) analyzeSwitchBody(body *ast.BlockStmt, inState atomState) atomState {
	if body == nil {
		return inState
	}
	var hasDefault bool
	out := atomState{
		terminated: true,
	}
	for _, stmt := range body.List {
		clause, ok := stmt.(*ast.CaseClause)
		if !ok {
			continue
		}
		if clause.List == nil {
			hasDefault = true
		}
		caseState := inState
		for _, expr := range clause.List {
			caseState = a.analyzeExpr(expr, caseState)
		}
		for _, bs := range clause.Body {
			if caseState.terminated {
				break
			}
			caseState = a.analyzeStmt(bs, caseState)
		}
		out = joinAtomState(out, caseState)
	}
	if !hasDefault {
		out = joinAtomState(out, inState)
	}
	return out
}

func (a *funcAtomAnalyzer) analyzeExpr(expr ast.Expr, state atomState) atomState {
	if expr == nil {
		return state
	}
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return a.analyzeExpr(e.X, state)
	case *ast.UnaryExpr:
		return a.analyzeExpr(e.X, state)
	case *ast.StarExpr:
		return a.analyzeExpr(e.X, state)
	case *ast.BinaryExpr:
		state = a.analyzeExpr(e.X, state)
		return a.analyzeExpr(e.Y, state)
	case *ast.SelectorExpr:
		return a.analyzeExpr(e.X, state)
	case *ast.IndexExpr:
		state = a.analyzeExpr(e.X, state)
		return a.analyzeExpr(e.Index, state)
	case *ast.IndexListExpr:
		state = a.analyzeExpr(e.X, state)
		for _, idx := range e.Indices {
			state = a.analyzeExpr(idx, state)
		}
		return state
	case *ast.SliceExpr:
		state = a.analyzeExpr(e.X, state)
		state = a.analyzeExpr(e.Low, state)
		state = a.analyzeExpr(e.High, state)
		return a.analyzeExpr(e.Max, state)
	case *ast.TypeAssertExpr:
		return a.analyzeExpr(e.X, state)
	case *ast.CompositeLit:
		for _, elt := range e.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				state = a.analyzeExpr(kv.Key, state)
				state = a.analyzeExpr(kv.Value, state)
			} else {
				state = a.analyzeExpr(elt, state)
			}
		}
		return state
	case *ast.FuncLit:
		// Do not analyze closure bodies inline; callbacks run asynchronously or when invoked.
		return state
	case *ast.CallExpr:
		// Evaluate receiver/callee expression and arguments before the call executes.
		state = a.analyzeExpr(e.Fun, state)
		for _, arg := range e.Args {
			state = a.analyzeExpr(arg, state)
		}
		if a.cfg.isPollCapableCall(e) {
			return a.onPoll(state, e.Pos())
		}
		if a.isMutatingCall(e) {
			return a.onMutate(state, e.Pos())
		}
		return state
	}
	return state
}

func (a *funcAtomAnalyzer) recordAliases(lhs, rhs []ast.Expr) {
	if len(lhs) == 0 || len(rhs) == 0 {
		return
	}
	for i, l := range lhs {
		id, ok := ast.Unparen(l).(*ast.Ident)
		if !ok || id.Name == "_" {
			continue
		}
		var v *types.Var
		if obj, ok := a.cfg.info.Defs[id].(*types.Var); ok {
			v = obj
		} else if obj, ok := a.cfg.info.Uses[id].(*types.Var); ok {
			v = obj
		}
		if v == nil || !isAliasableType(v.Type()) {
			continue
		}
		var r ast.Expr
		if len(rhs) == len(lhs) {
			r = rhs[i]
		} else if len(rhs) == 1 {
			r = rhs[0]
		}
		if r != nil && a.exprRootedAtWatched(r) {
			a.watchedVars[v] = true
		}
	}
}

func (a *funcAtomAnalyzer) recordRangeAliases(s *ast.RangeStmt) {
	if !a.exprRootedAtWatched(s.X) {
		return
	}
	for _, target := range []ast.Expr{s.Key, s.Value} {
		id, ok := ast.Unparen(target).(*ast.Ident)
		if !ok || id.Name == "_" {
			continue
		}
		var v *types.Var
		if obj, ok := a.cfg.info.Defs[id].(*types.Var); ok {
			v = obj
		} else if obj, ok := a.cfg.info.Uses[id].(*types.Var); ok {
			v = obj
		}
		if v != nil && isAliasableType(v.Type()) {
			a.watchedVars[v] = true
		}
	}
}

func isAliasableType(typ types.Type) bool {
	if typ == nil {
		return false
	}
	switch types.Unalias(typ).Underlying().(type) {
	case *types.Pointer, *types.Map, *types.Slice, *types.Struct:
		return true
	}
	return false
}

func (a *funcAtomAnalyzer) exprRootedAtWatched(expr ast.Expr) bool {
	if expr == nil {
		return false
	}
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		v, ok := a.cfg.info.Uses[e].(*types.Var)
		return ok && a.watchedVars[v]
	case *ast.SelectorExpr:
		return a.exprRootedAtWatched(e.X)
	case *ast.IndexExpr:
		return a.exprRootedAtWatched(e.X)
	case *ast.SliceExpr:
		return a.exprRootedAtWatched(e.X)
	case *ast.StarExpr:
		return a.exprRootedAtWatched(e.X)
	case *ast.UnaryExpr:
		if e.Op == token.AND {
			return a.exprRootedAtWatched(e.X)
		}
	case *ast.CallExpr:
		if sel, ok := ast.Unparen(e.Fun).(*ast.SelectorExpr); ok {
			if a.exprRootedAtWatched(sel.X) {
				return true
			}
		}
		if slices.ContainsFunc(e.Args, a.exprRootedAtWatched) {
			return true
		}
	}
	return false
}

func (a *funcAtomAnalyzer) isStateWriteTarget(lhs ast.Expr) bool {
	switch e := ast.Unparen(lhs).(type) {
	case *ast.SelectorExpr:
		return a.exprRootedAtWatched(e.X)
	case *ast.IndexExpr:
		return a.exprRootedAtWatched(e.X)
	case *ast.StarExpr:
		return a.exprRootedAtWatched(e.X)
	}
	return false
}

func (a *funcAtomAnalyzer) isMutatingCall(call *ast.CallExpr) bool {
	if a.cfg.info.Types[call.Fun].IsType() {
		return false
	}
	// Builtin delete(m, k) on a watched map.
	if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
		if b, ok := a.cfg.info.Uses[id].(*types.Builtin); ok && b.Name() == "delete" {
			return len(call.Args) >= 1 && a.exprRootedAtWatched(call.Args[0])
		}
	}

	callee := a.cfg.calleeFunc(call)
	if callee == nil {
		return false
	}

	// container/heap mutations on a watched slice/heap.
	if callee.Pkg() != nil && callee.Pkg().Path() == "container/heap" {
		switch callee.Name() {
		case "Push", "Pop", "Remove", "Fix", "Init":
			return len(call.Args) >= 1 && a.exprRootedAtWatched(call.Args[0])
		}
		return false
	}

	// Method calls on a receiver rooted at watched state.
	if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok && a.cfg.info.Selections[sel] != nil {
		if a.exprRootedAtWatched(sel.X) {
			recvType := a.cfg.info.TypeOf(sel.X)
			if a.cfg.isPeakMapOrShiftQueue(recvType) {
				switch callee.Name() {
				case "Set", "Delete", "Reset", "Push", "Pop":
					return true
				}
				return false
			}
			if callee.Pkg() == a.cfg.pkg {
				if a.cfg.calleeMutatesRecv(callee) {
					return true
				}
			}
		}
	}

	// Same-package helper calls that receive a watched root as an argument and mutate it.
	if callee.Pkg() == a.cfg.pkg {
		for i, arg := range call.Args {
			if a.exprRootedAtWatched(arg) && a.cfg.calleeMutatesParam(callee, i) {
				return true
			}
		}
	}

	return false
}

func (cfg *pollAtomicityConfig) calleeFunc(call *ast.CallExpr) *types.Func {
	if cfg.info.Types[call.Fun].IsType() {
		return nil
	}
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
		return nil
	}
	fn, _ := used(cfg.info.Uses[id]).(*types.Func)
	return fn
}

func (cfg *pollAtomicityConfig) isPollCapableCall(call *ast.CallExpr) bool {
	if cfg.info.Types[call.Fun].IsType() {
		return false
	}
	// Call to a func() variable named poll.
	if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
		if v, ok := cfg.info.Uses[id].(*types.Var); ok && v.Name() == "poll" {
			if sig, ok := v.Type().Underlying().(*types.Signature); ok && sig.Params().Len() == 0 && sig.Results().Len() == 0 {
				return true
			}
		}
	}

	callee := cfg.calleeFunc(call)
	if callee != nil {
		// Direct 0-arg Poll() method call, excluding poll.Noop / poll.Bounded.
		if callee.Name() == "Poll" {
			if sig, ok := callee.Type().(*types.Signature); ok && sig.Params().Len() == 0 {
				if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
					if cfg.isStaticNoopPoller(sel.X) {
						return false
					}
				}
				return true
			}
		}

		// Known implicit-poller heap helpers.
		if cfg.heapPkg != nil && callee.Pkg() == cfg.heapPkg {
			name := callee.Name()
			if !strings.HasSuffix(name, "Unpolled") {
				if name == "SharedString" || name == "RealmMaterialize" || strings.HasPrefix(name, "PollerPoll") {
					return true
				}
			}
		}
	}

	sig, ok := cfg.info.TypeOf(call.Fun).Underlying().(*types.Signature)
	if !ok {
		return false
	}

	// Check whether any parameter is a poll.Poller, poll.Mode, or *heap.Poller passed a non-noop arg.
	var hasPollerArg bool
	onlyHeapPoller := true
	for i := range min(sig.Params().Len(), len(call.Args)) {
		paramType := sig.Params().At(i).Type()
		isPollParam, isHeapPoller := cfg.classifyPollParamType(paramType)
		if !isPollParam {
			continue
		}
		if cfg.isStaticNoopPoller(call.Args[i]) {
			continue
		}
		hasPollerArg = true
		if !isHeapPoller {
			onlyHeapPoller = false
		}
	}
	if !hasPollerArg {
		return false
	}
	// For same-package helpers that take *heap.Poller (such as adapter asPoller), confirm the
	// helper body can actually poll.
	if onlyHeapPoller && callee != nil && callee.Pkg() == cfg.pkg {
		return cfg.calleeMayPoll(callee)
	}
	return true
}

func (cfg *pollAtomicityConfig) classifyPollParamType(typ types.Type) (isPollParam, isHeapPoller bool) {
	typ = types.Unalias(typ)
	if tp, ok := typ.(*types.TypeParam); ok {
		if cfg.constraintIncludesMode(tp.Constraint()) {
			return true, false
		}
		return false, false
	}
	if ptr, ok := typ.(*types.Pointer); ok {
		if named := namedType(ptr.Elem()); named != nil && cfg.heapPollerType != nil && named.Obj() == cfg.heapPollerType {
			return true, true
		}
		return false, false
	}
	named := namedType(typ)
	if named == nil {
		return false, false
	}
	obj := named.Obj()
	if cfg.pollerType != nil && obj == cfg.pollerType {
		return true, false
	}
	if cfg.modeType != nil && obj == cfg.modeType {
		return true, false
	}
	return false, false
}

func (cfg *pollAtomicityConfig) constraintIncludesMode(typ types.Type) bool {
	if cfg.modeType == nil {
		return false
	}
	if named := namedType(typ); named != nil && named.Obj() == cfg.modeType {
		return true
	}
	iface, ok := typ.Underlying().(*types.Interface)
	if !ok {
		return false
	}
	for etyp := range iface.EmbeddedTypes() {
		if cfg.constraintIncludesMode(etyp) {
			return true
		}
	}
	return false
}

func (cfg *pollAtomicityConfig) isStaticNoopPoller(expr ast.Expr) bool {
	expr = ast.Unparen(expr)
	if cfg.info.Types[expr].IsNil() {
		return true
	}
	if named := namedType(cfg.info.TypeOf(expr)); named != nil && cfg.noopType != nil && named.Obj() == cfg.noopType {
		return true
	}
	switch e := expr.(type) {
	case *ast.Ident:
		return cfg.boundedObj != nil && cfg.info.Uses[e] == cfg.boundedObj
	case *ast.SelectorExpr:
		return cfg.boundedObj != nil && cfg.info.Uses[e.Sel] == cfg.boundedObj
	case *ast.CallExpr:
		if len(e.Args) == 1 && cfg.info.Types[e.Fun].IsType() {
			if named := namedType(cfg.info.TypeOf(e.Fun)); named != nil && cfg.pollFuncType != nil && named.Obj() == cfg.pollFuncType {
				return cfg.info.Types[ast.Unparen(e.Args[0])].IsNil()
			}
		}
	}
	return false
}

func (cfg *pollAtomicityConfig) calleeMayPoll(fn *types.Func) bool {
	if v, ok := cfg.pollCache[fn]; ok {
		return v
	}
	if cfg.pollVisiting[fn] {
		return false
	}
	decl := cfg.samePkgDecls[fn]
	if decl == nil || decl.Body == nil {
		return false
	}
	cfg.pollVisiting[fn] = true
	defer delete(cfg.pollVisiting, fn)

	var polls bool
	ast.Inspect(decl.Body, func(n ast.Node) bool {
		if polls {
			return false
		}
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if cfg.isPollCapableCall(call) {
			polls = true
			return false
		}
		return true
	})
	cfg.pollCache[fn] = polls
	return polls
}

func (cfg *pollAtomicityConfig) calleeMutatesRecv(fn *types.Func) bool {
	if v, ok := cfg.mutCache[fn]; ok {
		return v
	}
	if cfg.mutVisiting[fn] {
		return false
	}
	decl := cfg.samePkgDecls[fn]
	if decl == nil || decl.Body == nil {
		return false
	}
	sig := fn.Type().(*types.Signature)
	recv := sig.Recv()
	if recv == nil {
		return false
	}
	cfg.mutVisiting[fn] = true
	defer delete(cfg.mutVisiting, fn)

	mutates := cfg.bodyMutatesVar(decl.Body, recv)
	cfg.mutCache[fn] = mutates
	return mutates
}

func (cfg *pollAtomicityConfig) calleeMutatesParam(fn *types.Func, idx int) bool {
	key := paramMutKey{
		fn:  fn,
		idx: idx,
	}
	if v, ok := cfg.paramMutCache[key]; ok {
		return v
	}
	if cfg.paramVisiting[key] {
		return false
	}
	decl := cfg.samePkgDecls[fn]
	if decl == nil || decl.Body == nil {
		return false
	}
	sig := fn.Type().(*types.Signature)
	if idx < 0 || idx >= sig.Params().Len() {
		return false
	}
	param := sig.Params().At(idx)
	cfg.paramVisiting[key] = true
	defer delete(cfg.paramVisiting, key)

	mutates := cfg.bodyMutatesVar(decl.Body, param)
	cfg.paramMutCache[key] = mutates
	return mutates
}

func (cfg *pollAtomicityConfig) bodyMutatesVar(body *ast.BlockStmt, root *types.Var) bool {
	a := &funcAtomAnalyzer{
		cfg: cfg,
		watchedVars: map[*types.Var]bool{
			root: true,
		},
	}
	var mutates bool
	ast.Inspect(body, func(n ast.Node) bool {
		if mutates {
			return false
		}
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		switch s := n.(type) {
		case *ast.AssignStmt:
			a.recordAliases(s.Lhs, s.Rhs)
			if slices.ContainsFunc(s.Lhs, a.isStateWriteTarget) {
				mutates = true
				return false
			}
		case *ast.IncDecStmt:
			if a.isStateWriteTarget(s.X) {
				mutates = true
				return false
			}
		case *ast.CallExpr:
			if !cfg.isPollCapableCall(s) && a.isMutatingCall(s) {
				mutates = true
				return false
			}
		}
		return true
	})
	return mutates
}

// TestPollAtomicityUnit verifies the static poll-atomicity analyzer on synthetic Go snippets.
func TestPollAtomicityUnit(t *testing.T) {
	t.Parallel()

	const pollStub = `package poll

type Mode interface {
	Poll()
	isPollMode()
}

type Noop struct{}
func (Noop) Poll() {}
func (Noop) isPollMode() {}

type Poller interface {
	Poll()
}

var Bounded Poller = Noop{}

type Func func()
func (f Func) Poll() {}

type PeakMap[K comparable, V any] struct {
	m map[K]V
}
func (m *PeakMap[K, V]) Set(k K, v V) {}
func (m *PeakMap[K, V]) Delete(k K) {}
func (m *PeakMap[K, V]) ShrinkIfNeeded(p Poller, minCap int) bool { return false }

func ShrinkSlice[T any](p Poller, s []T, minCap int) []T { return s }
`
	const runtimeStub = `package runtime

type Cleanup struct{}
func (Cleanup) Stop() {}
`

	checkSnippet := func(t *testing.T, src string) []pollAtomicityViolation {
		t.Helper()
		fset := token.NewFileSet()

		parseAndCheck := func(path, code string, imp types.Importer) (*types.Package, []*ast.File, types.Info) {
			file, err := parser.ParseFile(fset, path+".go", code, parser.ParseComments)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			info := types.Info{
				Types:      map[ast.Expr]types.TypeAndValue{},
				Defs:       map[*ast.Ident]types.Object{},
				Uses:       map[*ast.Ident]types.Object{},
				Selections: map[*ast.SelectorExpr]*types.Selection{},
				Instances:  map[*ast.Ident]types.Instance{},
			}
			conf := types.Config{
				Importer: imp,
			}
			pkg, err := conf.Check(path, fset, []*ast.File{file}, &info)
			if err != nil {
				t.Fatalf("type-check %s: %v", path, err)
			}
			return pkg, []*ast.File{file}, info
		}

		pkgs := map[string]*types.Package{}
		imp := importerFunc(func(path string) (*types.Package, error) {
			if p := pkgs[path]; p != nil {
				return p, nil
			}
			return nil, fmt.Errorf("unexpected import %q", path)
		})

		pollPkg, _, _ := parseAndCheck("poll", pollStub, imp)
		pkgs["poll"] = pollPkg
		runtimePkg, _, _ := parseAndCheck("runtime", runtimeStub, imp)
		pkgs["runtime"] = runtimePkg

		samplePkg, files, info := parseAndCheck("sample", src, imp)
		cp := &checkedPackage{
			path:  "sample",
			pkg:   samplePkg,
			fset:  fset,
			files: files,
			info:  info,
		}
		cfg := newPollAtomicityConfig(cp, pollPkg, nil, runtimePkg)
		var all []pollAtomicityViolation
		for _, decl := range files[0].Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			fobj, ok := info.Defs[fn.Name].(*types.Func)
			if !ok {
				continue
			}
			if fobj.Name() == "target" {
				all = append(all, cfg.analyzeFunc(fn, fobj)...)
			}
		}
		return all
	}

	tests := []struct {
		name           string
		src            string
		wantViolations int
	}{
		{
			name: "prepare_poll_then_commit_mutate_passes",
			src: `package sample
import "poll"
type S struct {
	x int
	m poll.PeakMap[int, int]
}
func (s *S) target(p poll.Poller) {
	p.Poll()
	s.x = 1
	s.m.Set(1, 2)
}
`,
			wantViolations: 0,
		},
		{
			name: "commit_mutate_then_post_commit_shrink_passes",
			src: `package sample
import "poll"
type S struct {
	x int
	m poll.PeakMap[int, int]
}
func (s *S) target(p poll.Poller) {
	s.x = 1
	s.m.Delete(1)
	s.m.ShrinkIfNeeded(p, 64)
}
`,
			wantViolations: 0,
		},
		{
			name: "mutate_poll_mutate_fails",
			src: `package sample
import "poll"
type S struct {
	x int
	y int
}
func (s *S) target(p poll.Poller) {
	s.x = 1
	p.Poll()
	s.y = 2
}
`,
			wantViolations: 1,
		},
		{
			name: "mutate_poll_before_returning_cleanup_fails",
			src: `package sample
import (
	"poll"
	"runtime"
)
type S struct {
	m poll.PeakMap[int, int]
	c runtime.Cleanup
}
func (s *S) target(p poll.Poller) (runtime.Cleanup, bool) {
	s.m.Delete(1)
	s.m.ShrinkIfNeeded(p, 64)
	return s.c, true
}
`,
			wantViolations: 1,
		},
		{
			name: "mutate_with_noop_and_bounded_passes",
			src: `package sample
import (
	"poll"
	"runtime"
)
type S struct {
	x int
	m poll.PeakMap[int, int]
	c runtime.Cleanup
}
func (s *S) target() (runtime.Cleanup, bool) {
	s.m.Delete(1)
	s.m.ShrinkIfNeeded(poll.Noop{}, 64)
	s.m.ShrinkIfNeeded(poll.Bounded, 64)
	s.x = 2
	return s.c, true
}
`,
			wantViolations: 0,
		},
		{
			name: "branch_mutate_poll_then_merge_mutate_fails",
			src: `package sample
import "poll"
type S struct {
	x int
	y int
}
func (s *S) target(p poll.Poller, cond bool) {
	if cond {
		s.x = 1
		p.Poll()
	}
	s.y = 2
}
`,
			wantViolations: 1,
		},
		{
			name: "disjoint_branches_prepare_commit_passes",
			src: `package sample
import "poll"
type S struct {
	x int
	y int
}
func (s *S) target(p poll.Poller, cond bool) {
	if cond {
		s.x = 1
		p.Poll()
		return
	}
	s.y = 2
}
`,
			wantViolations: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := checkSnippet(t, tc.src)
			if len(got) != tc.wantViolations {
				var msgs []string
				for _, v := range got {
					msgs = append(msgs, fmt.Sprintf("%s: %s", v.pos, v.msg))
				}
				slices.Sort(msgs)
				t.Errorf("got %d violations, want %d:\n%s", len(got), tc.wantViolations, strings.Join(msgs, "\n"))
			}
		})
	}
}

type importerFunc func(path string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) {
	return f(path)
}

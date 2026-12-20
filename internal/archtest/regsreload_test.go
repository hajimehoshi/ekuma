// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"testing"
)

// TestInterpRegsReload verifies that in interp.go and interpslow.go, the local
// regs slice is not used after any call whose transitive call graph reaches
// growStack, ensureStack, or runFrame without an intervening reload.
func TestInterpRegsReload(t *testing.T) {
	t.Parallel()
	checkPrograms(t, []string{"../runtime/..."}, func(t *testing.T, prog *program) {
		var engPkg *checkedPackage
		for i := range prog.engine {
			if prog.engine[i].path == enginePath {
				engPkg = &prog.engine[i]
				break
			}
		}
		if engPkg == nil {
			t.Fatal("missing engine package")
		}

		// Build package-local call graph and identify non-returning functions.
		funcDecls := map[*types.Func]*ast.FuncDecl{}
		callGraph := map[*types.Func][]*types.Func{}
		for _, file := range engPkg.files {
			for _, decl := range file.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				fn, ok := engPkg.info.Defs[fd.Name].(*types.Func)
				if !ok {
					continue
				}
				orig := fn.Origin()
				funcDecls[orig] = fd
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					if callee, ok := used(exprObj(&engPkg.info, call.Fun)).(*types.Func); ok && callee.Pkg() == engPkg.pkg {
						callGraph[orig] = append(callGraph[orig], callee.Origin())
					}
					return true
				})
			}
		}

		// Find the root stack-moving functions.
		stackMovers := map[*types.Func]bool{}
		for fn := range funcDecls {
			switch fn.Name() {
			case "growStack", "ensureStack", "runFrame":
				stackMovers[fn] = true
			}
		}
		if len(stackMovers) < 3 {
			t.Fatalf("expected growStack, ensureStack, and runFrame; found %d", len(stackMovers))
		}

		// Compute the reverse reachability set: every function in engine that
		// transitively calls growStack, ensureStack, or runFrame.
		revGraph := map[*types.Func][]*types.Func{}
		for caller, callees := range callGraph {
			for _, callee := range callees {
				revGraph[callee] = append(revGraph[callee], caller)
			}
		}
		mayMoveStack := map[*types.Func]bool{}
		var queue []*types.Func
		for root := range stackMovers {
			mayMoveStack[root] = true
			queue = append(queue, root)
		}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, caller := range revGraph[cur] {
				if !mayMoveStack[caller] {
					mayMoveStack[caller] = true
					queue = append(queue, caller)
				}
			}
		}

		// Exclude placeCallArgs: it only calls ensureStack when fr.gen != nil,
		// where regs points to the heap-allocated generator slice rather than ag.stack.
		for fn := range mayMoveStack {
			if fn.Name() == "placeCallArgs" {
				delete(mayMoveStack, fn)
			}
		}

		// Compute definitely-panicking (non-returning) functions in engine so
		// throw helpers do not pollute post-branch dataflow state.
		neverReturns := map[*types.Func]bool{}
		for {
			changed := false
			for fn, fd := range funcDecls {
				if neverReturns[fn] {
					continue
				}
				if blockNeverReturns(fd.Body, &engPkg.info, neverReturns) {
					neverReturns[fn] = true
					changed = true
				}
			}
			if !changed {
				break
			}
		}

		// Find reload and frame-transition helpers that return a fresh regs slice.
		var reloadFn *types.Func
		freshRegsHelpers := map[*types.Func]bool{}
		for fn := range funcDecls {
			switch fn.Name() {
			case "reload":
				reloadFn = fn
			case "execFast", "execDisposeOp", "execDynamicScopeOp", "execClassDecorateImportOp",
				"pushForwardCtorFrames", "pushInlineNewFrame", "popFrameToCaller":
				freshRegsHelpers[fn] = true
			}
		}
		if reloadFn == nil {
			t.Fatal("missing (*agent).reload")
		}

		checker := &regsReloadChecker{
			t:                t,
			pkg:              engPkg,
			mayMoveStack:     mayMoveStack,
			neverReturns:     neverReturns,
			reloadFn:         reloadFn,
			freshRegsHelpers: freshRegsHelpers,
		}

		checkedFuncs := 0
		for _, file := range engPkg.files {
			base := filepath.Base(engPkg.fset.Position(file.Pos()).Filename)
			if base != "interp.go" && base != "interpslow.go" {
				continue
			}
			for _, decl := range file.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				regsVar := findRegsVar(fd, &engPkg.info)
				if regsVar == nil {
					continue
				}
				checkedFuncs++
				checker.checkFunc(fd, regsVar)
			}
		}
		if checkedFuncs < 4 {
			t.Fatalf("expected at least 4 functions with regs in interp.go/interpslow.go, checked %d", checkedFuncs)
		}
	})
}

func exprObj(info *types.Info, e ast.Expr) types.Object {
	switch e := e.(type) {
	case *ast.Ident:
		return info.Uses[e]
	case *ast.SelectorExpr:
		return info.Uses[e.Sel]
	case *ast.ParenExpr:
		return exprObj(info, e.X)
	}
	return nil
}

func blockNeverReturns(blk *ast.BlockStmt, info *types.Info, neverReturns map[*types.Func]bool) bool {
	for _, stmt := range blk.List {
		if stmtNeverReturns(stmt, info, neverReturns) {
			return true
		}
	}
	return false
}

func stmtNeverReturns(stmt ast.Stmt, info *types.Info, neverReturns map[*types.Func]bool) bool {
	switch s := stmt.(type) {
	case *ast.ExprStmt:
		call, ok := s.X.(*ast.CallExpr)
		if !ok {
			return false
		}
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "panic" {
			return true
		}
		if callee, ok := used(exprObj(info, call.Fun)).(*types.Func); ok && neverReturns[callee] {
			return true
		}
	case *ast.BlockStmt:
		return blockNeverReturns(s, info, neverReturns)
	case *ast.IfStmt:
		if s.Else == nil {
			return false
		}
		return blockNeverReturns(s.Body, info, neverReturns) && stmtNeverReturns(s.Else, info, neverReturns)
	}
	return false
}

func findRegsVar(fd *ast.FuncDecl, info *types.Info) *types.Var {
	if fd.Type.Params != nil {
		for _, field := range fd.Type.Params.List {
			for _, name := range field.Names {
				if name.Name == "regs" {
					if v, ok := info.Defs[name].(*types.Var); ok {
						return v
					}
				}
			}
		}
	}
	var found *types.Var
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if found != nil {
			return false
		}
		assign, ok := n.(*ast.AssignStmt)
		if !ok || assign.Tok != token.DEFINE {
			return true
		}
		for _, lhs := range assign.Lhs {
			if id, ok := lhs.(*ast.Ident); ok && id.Name == "regs" {
				if v, ok := info.Defs[id].(*types.Var); ok {
					found = v
					return false
				}
			}
		}
		return true
	})
	return found
}

// regsState is the abstract staleness state of the local regs slice.
type regsState struct {
	reachable bool
	stale     bool
	// mover is the call that most recently made regs stale on a path to this point.
	mover *ast.CallExpr
}

func (s regsState) join(other regsState) regsState {
	if !s.reachable {
		return other
	}
	if !other.reachable {
		return s
	}
	if s.stale {
		return s
	}
	return other
}

type regsReloadChecker struct {
	t                *testing.T
	pkg              *checkedPackage
	mayMoveStack     map[*types.Func]bool
	neverReturns     map[*types.Func]bool
	reloadFn         *types.Func
	freshRegsHelpers map[*types.Func]bool
}

type funcFlowContext struct {
	regsVar      *types.Var
	returnsRegs  bool
	labelStates  map[string]regsState
	labelChanged bool
	reported     map[token.Pos]bool
}

func (c *regsReloadChecker) checkFunc(fd *ast.FuncDecl, regsVar *types.Var) {
	returnsRegs := false
	if fd.Type.Results != nil {
		for _, field := range fd.Type.Results.List {
			if tv, ok := c.pkg.info.Types[field.Type]; ok {
				if s, ok := tv.Type.(*types.Slice); ok && namedType(s.Elem()) != nil && namedType(s.Elem()).Obj().Name() == "Value" {
					returnsRegs = true
				}
			}
		}
	}

	ctx := &funcFlowContext{
		regsVar:     regsVar,
		returnsRegs: returnsRegs,
		labelStates: map[string]regsState{},
		reported:    map[token.Pos]bool{},
	}

	// Iterate to a fixed point so backward gotos and loop back-edges propagate staleness.
	for range 16 {
		ctx.labelChanged = false
		init := regsState{
			reachable: true,
		}
		c.walkStmts(ctx, fd.Body.List, init, nil, nil, false)
		if !ctx.labelChanged {
			break
		}
	}
	// Run one final pass that reports violations after fixed-point convergence.
	init := regsState{
		reachable: true,
	}
	c.walkStmts(ctx, fd.Body.List, init, nil, nil, true)
}

func (c *regsReloadChecker) reportViolation(ctx *funcFlowContext, usePos token.Pos, mover *ast.CallExpr) {
	if ctx.reported[mover.Pos()] {
		return
	}
	ctx.reported[mover.Pos()] = true
	useP := c.pkg.fset.Position(usePos)
	moverP := c.pkg.fset.Position(mover.Pos())
	c.t.Errorf("%v: regs used without ag.reload after stack-moving call at %v", useP, moverP)
}

func (c *regsReloadChecker) walkStmts(ctx *funcFlowContext, stmts []ast.Stmt, st regsState, breakOut, contOut *regsState, report bool) regsState {
	for _, stmt := range stmts {
		st = c.walkStmt(ctx, stmt, st, breakOut, contOut, report)
	}
	return st
}

func (c *regsReloadChecker) walkStmt(ctx *funcFlowContext, stmt ast.Stmt, st regsState, breakOut, contOut *regsState, report bool) regsState {
	if stmt == nil {
		return st
	}
	if lbl, ok := stmt.(*ast.LabeledStmt); ok {
		prev := ctx.labelStates[lbl.Label.Name]
		merged := prev.join(st)
		if merged.reachable != prev.reachable || merged.stale != prev.stale {
			ctx.labelStates[lbl.Label.Name] = merged
			ctx.labelChanged = true
		}
		return c.walkStmt(ctx, lbl.Stmt, merged, breakOut, contOut, report)
	}
	if !st.reachable {
		return st
	}

	switch s := stmt.(type) {
	case *ast.BlockStmt:
		return c.walkStmts(ctx, s.List, st, breakOut, contOut, report)

	case *ast.DeclStmt:
		if gd, ok := s.Decl.(*ast.GenDecl); ok {
			for _, spec := range gd.Specs {
				if vs, ok := spec.(*ast.ValueSpec); ok {
					for _, val := range vs.Values {
						st = c.walkExpr(ctx, val, st, report)
					}
				}
			}
		}
		return st

	case *ast.AssignStmt:
		return c.walkAssign(ctx, s, st, report)

	case *ast.ExprStmt:
		st = c.walkExpr(ctx, s.X, st, report)
		if stmtNeverReturns(s, &c.pkg.info, c.neverReturns) {
			return regsState{}
		}
		return st

	case *ast.IncDecStmt:
		return c.walkExpr(ctx, s.X, st, report)

	case *ast.ReturnStmt:
		for _, res := range s.Results {
			if ctx.returnsRegs && c.isRegsIdent(ctx, res) {
				if st.stale && report {
					c.reportViolation(ctx, res.Pos(), st.mover)
				}
				continue
			}
			st = c.walkExpr(ctx, res, st, report)
		}
		return regsState{}

	case *ast.BranchStmt:
		switch s.Tok {
		case token.GOTO:
			prev := ctx.labelStates[s.Label.Name]
			merged := prev.join(st)
			if merged.reachable != prev.reachable || merged.stale != prev.stale {
				ctx.labelStates[s.Label.Name] = merged
				ctx.labelChanged = true
			}
		case token.BREAK:
			if breakOut != nil {
				*breakOut = breakOut.join(st)
			}
		case token.CONTINUE:
			if contOut != nil {
				*contOut = contOut.join(st)
			}
		}
		return regsState{}

	case *ast.IfStmt:
		if s.Init != nil {
			st = c.walkStmt(ctx, s.Init, st, breakOut, contOut, report)
		}
		st = c.walkExpr(ctx, s.Cond, st, report)
		thenSt := c.walkStmts(ctx, s.Body.List, st, breakOut, contOut, report)
		elseSt := st
		if s.Else != nil {
			elseSt = c.walkStmt(ctx, s.Else, st, breakOut, contOut, report)
		}
		return thenSt.join(elseSt)

	case *ast.SwitchStmt:
		if s.Init != nil {
			st = c.walkStmt(ctx, s.Init, st, breakOut, contOut, report)
		}
		if s.Tag != nil {
			st = c.walkExpr(ctx, s.Tag, st, report)
		}
		var out regsState
		hasDefault := false
		var fallIn regsState
		for idx, item := range s.Body.List {
			cc := item.(*ast.CaseClause)
			caseSt := st
			for _, e := range cc.List {
				caseSt = c.walkExpr(ctx, e, caseSt, report)
			}
			if cc.List == nil {
				hasDefault = true
			}
			caseSt = caseSt.join(fallIn)
			fallIn = regsState{}
			var swBreak regsState
			endSt := c.walkStmts(ctx, cc.Body, caseSt, &swBreak, contOut, report)
			if len(cc.Body) > 0 {
				if br, ok := cc.Body[len(cc.Body)-1].(*ast.BranchStmt); ok && br.Tok == token.FALLTHROUGH && idx+1 < len(s.Body.List) {
					fallIn = endSt
					out = out.join(swBreak)
					continue
				}
			}
			out = out.join(endSt).join(swBreak)
		}
		if !hasDefault {
			out = out.join(st)
		}
		return out

	case *ast.ForStmt:
		if s.Init != nil {
			st = c.walkStmt(ctx, s.Init, st, breakOut, contOut, report)
		}
		loopIn := st
		var loopBreak regsState
		for range 8 {
			condSt := loopIn
			if s.Cond != nil {
				condSt = c.walkExpr(ctx, s.Cond, condSt, false)
			}
			var loopCont regsState
			bodyEnd := c.walkStmts(ctx, s.Body.List, condSt, &loopBreak, &loopCont, false)
			postIn := bodyEnd.join(loopCont)
			if s.Post != nil {
				postIn = c.walkStmt(ctx, s.Post, postIn, nil, nil, false)
			}
			nextIn := loopIn.join(postIn)
			if nextIn.reachable == loopIn.reachable && nextIn.stale == loopIn.stale {
				break
			}
			loopIn = nextIn
		}
		if report {
			condSt := loopIn
			if s.Cond != nil {
				condSt = c.walkExpr(ctx, s.Cond, condSt, true)
			}
			var dummyBreak, dummyCont regsState
			bodyEnd := c.walkStmts(ctx, s.Body.List, condSt, &dummyBreak, &dummyCont, true)
			postIn := bodyEnd.join(dummyCont)
			if s.Post != nil {
				c.walkStmt(ctx, s.Post, postIn, nil, nil, true)
			}
		}
		if s.Cond == nil {
			return loopBreak
		}
		return loopIn.join(loopBreak)

	case *ast.RangeStmt:
		st = c.walkExpr(ctx, s.X, st, report)
		loopIn := st
		var loopBreak regsState
		for range 8 {
			var loopCont regsState
			bodyEnd := c.walkStmts(ctx, s.Body.List, loopIn, &loopBreak, &loopCont, false)
			nextIn := loopIn.join(bodyEnd).join(loopCont)
			if nextIn.reachable == loopIn.reachable && nextIn.stale == loopIn.stale {
				break
			}
			loopIn = nextIn
		}
		if report {
			var dummyBreak, dummyCont regsState
			c.walkStmts(ctx, s.Body.List, loopIn, &dummyBreak, &dummyCont, true)
		}
		return loopIn.join(loopBreak)

	case *ast.DeferStmt:
		return st
	}
	return st
}

func (c *regsReloadChecker) walkAssign(ctx *funcFlowContext, s *ast.AssignStmt, st regsState, report bool) regsState {
	// Check if regs is being refreshed on the LHS.
	assignsRegs := false
	for _, lhs := range s.Lhs {
		if c.isRegsIdent(ctx, lhs) {
			assignsRegs = true
		}
	}

	// Special case: regs = ag.reload(regs, ...) or fp, pc, regs = helper(...).
	if assignsRegs && len(s.Rhs) == 1 {
		if call, ok := s.Rhs[0].(*ast.CallExpr); ok {
			callee, _ := used(exprObj(&c.pkg.info, call.Fun)).(*types.Func)
			if callee == c.reloadFn {
				// Evaluate non-regs arguments (e.g., base, fp) but allow passing stale regs to reload.
				for idx, arg := range call.Args {
					if idx == 0 && c.isRegsIdent(ctx, arg) {
						continue
					}
					st = c.walkExpr(ctx, arg, st, report)
				}
				return regsState{
					reachable: true,
				}
			}
			if callee != nil && c.freshRegsHelpers[callee] {
				for _, arg := range call.Args {
					st = c.walkExpr(ctx, arg, st, report)
				}
				return regsState{
					reachable: true,
				}
			}
		}
	}

	// Evaluate LHS index expressions (e.g., regs[i.A] = expr) and RHS expressions.
	// In Go, LHS index expressions and RHS expressions are evaluated before assignment;
	// check RHS first for calls, then LHS writes to regs[...].
	for _, rhs := range s.Rhs {
		st = c.walkExpr(ctx, rhs, st, report)
	}
	for _, lhs := range s.Lhs {
		if c.isRegsIdent(ctx, lhs) {
			// Direct reassignment of regs (e.g., regs = ag.stack[...], regs = fr.registers(ag.stack), regs = fr.gen.regs).
			st = regsState{
				reachable: true,
			}
			continue
		}
		st = c.walkExpr(ctx, lhs, st, report)
	}
	return st
}

func (c *regsReloadChecker) walkExpr(ctx *funcFlowContext, expr ast.Expr, st regsState, report bool) regsState {
	if expr == nil || !st.reachable {
		return st
	}
	switch e := expr.(type) {
	case *ast.Ident:
		if c.isRegsIdent(ctx, e) && st.stale && report {
			c.reportViolation(ctx, e.Pos(), st.mover)
		}
	case *ast.ParenExpr:
		return c.walkExpr(ctx, e.X, st, report)
	case *ast.UnaryExpr:
		return c.walkExpr(ctx, e.X, st, report)
	case *ast.StarExpr:
		return c.walkExpr(ctx, e.X, st, report)
	case *ast.BinaryExpr:
		st = c.walkExpr(ctx, e.X, st, report)
		return c.walkExpr(ctx, e.Y, st, report)
	case *ast.SelectorExpr:
		return c.walkExpr(ctx, e.X, st, report)
	case *ast.IndexExpr:
		st = c.walkExpr(ctx, e.X, st, report)
		return c.walkExpr(ctx, e.Index, st, report)
	case *ast.SliceExpr:
		st = c.walkExpr(ctx, e.X, st, report)
		st = c.walkExpr(ctx, e.Low, st, report)
		st = c.walkExpr(ctx, e.High, st, report)
		return c.walkExpr(ctx, e.Max, st, report)
	case *ast.TypeAssertExpr:
		return c.walkExpr(ctx, e.X, st, report)
	case *ast.CompositeLit:
		for _, elt := range e.Elts {
			st = c.walkExpr(ctx, elt, st, report)
		}
	case *ast.KeyValueExpr:
		st = c.walkExpr(ctx, e.Key, st, report)
		return c.walkExpr(ctx, e.Value, st, report)
	case *ast.CallExpr:
		st = c.walkExpr(ctx, e.Fun, st, report)
		for _, arg := range e.Args {
			st = c.walkExpr(ctx, arg, st, report)
		}
		if callee, ok := used(exprObj(&c.pkg.info, e.Fun)).(*types.Func); ok {
			if c.mayMoveStack[callee] && !c.neverReturns[callee] {
				st.stale = true
				st.mover = e
			}
		}
	}
	return st
}

func (c *regsReloadChecker) isRegsIdent(ctx *funcFlowContext, expr ast.Expr) bool {
	id, ok := expr.(*ast.Ident)
	if !ok {
		return false
	}
	return c.pkg.info.Uses[id] == ctx.regsVar || c.pkg.info.Defs[id] == ctx.regsVar
}

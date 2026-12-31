// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler

import (
	"slices"

	"github.com/hajimehoshi/ekuma/internal/ast"
	"github.com/hajimehoshi/ekuma/internal/bytecode"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/srcpos"
	"github.com/hajimehoshi/ekuma/internal/wtf8"
)

// CompileEval compiles the program prog as the eval code of a direct eval at the call site
// that scope describes, or of an indirect eval when scope describes no variables. The returned
// function reaches the variables of the call site as its upvalues and returns the completion
// value of the code. poller, when not nil, is called now and then during a long compilation, and
// may stop it by panicking.
func CompileEval(poller poll.Poller, prog *ast.Program, file string, scope *bytecode.EvalScope) (f *bytecode.Func, err error) {
	c := newCompiler(prog, file)
	defer c.release()
	c.poll = poller
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(*Error)
			if !ok {
				panic(r)
			}
			f, err = nil, e
		}
		c.pacer.Flush(poller)
	}()
	// Clone prog.Source unconditionally because Go string subslices can pin a
	// larger backing buffer even when their length matches the reported backing length.
	c.lines = srcpos.NewTable(wtf8.Clone(poller, prog.Source))
	c.detachedSource = true
	f = c.compileEval(scope)
	c.detachFuncStrings(f)
	return validated(f), nil
}

// evalOuter is what the eval code being compiled sees of its call site.
type evalOuter struct {
	scope *bytecode.EvalScope
	vars  poll.StringMap[string, *bytecode.EvalVar]

	// binds holds the bindings that stand for the variables of the call site.
	binds poll.StringMap[string, *binding]

	// varBinds holds bindings for variable-environment slots that differ from binds because a
	// catch parameter shadows them.
	varBinds poll.StringMap[string, *binding]

	// hoisted holds the names of the block-level functions that are also var-scoped.
	hoisted poll.StringSet[string]

	// callerEnvNode caches the EvalBindings chain representing this eval's call site for
	// nested direct evals inside this eval code.
	callerEnvNode  *bytecode.EvalBindings
	callerEnvBuilt bool
}

var evalBindKinds = [...]bindKind{
	bytecode.EvalVarVar:      bindVar,
	bytecode.EvalVarLet:      bindLet,
	bytecode.EvalVarConst:    bindConst,
	bytecode.EvalVarClass:    bindClass,
	bytecode.EvalVarImport:   bindImport,
	bytecode.EvalVarFuncName: bindFuncName,
	bytecode.EvalVarPseudo:   bindPseudo,
}

var evalVarKinds = [...]bytecode.EvalVarKind{
	bindVar:      bytecode.EvalVarVar,
	bindLet:      bytecode.EvalVarLet,
	bindConst:    bytecode.EvalVarConst,
	bindClass:    bytecode.EvalVarClass,
	bindImport:   bytecode.EvalVarImport,
	bindFuncName: bytecode.EvalVarFuncName,
	bindPseudo:   bytecode.EvalVarPseudo,
}

func isStaticEvalName(name string) bool {
	return name == "this" || name == "new.target" || len(name) > 0 && (name[0] == '#' || name[0] == '%')
}

// maxEvalEnvDepth is the maximum captured evalEnv chain depth supported for direct eval.
const maxEvalEnvDepth = 1 << 20

// flattenEvalBindings populates vars by walking the parent-linked EvalBindings chain of es.
func flattenEvalBindings(c *compiler, es *bytecode.EvalScope, vars *poll.StringMap[string, *bytecode.EvalVar]) {
	var envDepth uint32
	sameFunc := true
	inner := true
	var outerWiths int32
	curFuncWiths := es.WithDepth

	for node := es.Bindings; node != nil; node = node.Parent {
		c.step()
		if node.EnvLink {
			if envDepth >= maxEvalEnvDepth {
				c.failAt(0, "direct eval scope nesting limit exceeded")
			}
			envDepth++
		}
		for i := range node.Vars {
			c.step()
			v := &node.Vars[i]
			var inVarEnv, blocksVar bool
			var depth int32
			var local bool
			var index int32
			var vEnvDepth uint32

			if node.IsEvalOuter {
				if v.EnvDepth > maxEvalEnvDepth || v.VarEnvDepth > maxEvalEnvDepth {
					c.failAt(0, "direct eval scope nesting limit exceeded")
				}
				inVarEnv = sameFunc && !es.Strict && v.InVarEnv
				blocksVar = sameFunc && !es.Strict && v.BlocksVar
				if es.Depth > 0 && !isStaticEvalName(v.Name) {
					depth = outerWiths + curFuncWiths + v.Depth
				}
				local = v.Local
				index = v.Index
				vEnvDepth = v.EnvDepth
			} else {
				inVarEnv = sameFunc && es.HasVarEnv && node.IsVarEnv && v.Kind == bytecode.EvalVarVar
				blocksVar = sameFunc && !es.Strict && inner && !inVarEnv && !v.Catch && v.Kind != bytecode.EvalVarFuncName
				if es.Depth > 0 && !isStaticEvalName(v.Name) {
					depth = outerWiths + (curFuncWiths - node.Withs)
				}
				local = v.Local && envDepth == 0
				index = v.Index
				vEnvDepth = envDepth
			}

			if existing, ok := vars.Get(c.poll, &c.pacer, v.Name); ok {
				existing.BlocksVar = existing.BlocksVar || blocksVar
				if inVarEnv {
					existing.InVarEnv = true
					if node.IsEvalOuter {
						existing.VarLocal = v.VarLocal
						existing.VarIndex = v.VarIndex
						existing.VarEnvDepth = v.VarEnvDepth
						existing.VarCheck = v.VarCheck
					} else {
						existing.VarLocal = local
						existing.VarIndex = index
						existing.VarEnvDepth = vEnvDepth
						existing.VarCheck = v.Check
					}
				}
				continue
			}

			evVar := bytecode.EvalVar{
				Name:      v.Name,
				Kind:      v.Kind,
				Index:     index,
				Depth:     depth,
				InVarEnv:  inVarEnv,
				BlocksVar: blocksVar,
				Check:     v.Check,
				Local:     local,
				EnvDepth:  vEnvDepth,
			}
			if inVarEnv {
				if node.IsEvalOuter {
					evVar.VarLocal = v.VarLocal
					evVar.VarIndex = v.VarIndex
					evVar.VarEnvDepth = v.VarEnvDepth
					evVar.VarCheck = v.VarCheck
				} else {
					evVar.VarLocal = local
					evVar.VarIndex = index
					evVar.VarEnvDepth = vEnvDepth
					evVar.VarCheck = v.Check
				}
			}
			vars.Set(c.poll, &c.pacer, v.Name, &evVar)
		}
		if sameFunc && es.HasVarEnv && node.IsVarEnv {
			inner = false
		}
		if node.CrossFunc {
			outerWiths += curFuncWiths
			curFuncWiths = node.OuterWithDepth
		}
		if node.OuterFunc {
			sameFunc = false
		}
	}
}

// callerEnvBindings returns the EvalBindings chain representing this eval's call site as
// EnvLink nodes, matching ExecutionContext.buildCallerEvalEnv at runtime.
func (e *evalOuter) callerEnvBindings(c *compiler) *bytecode.EvalBindings {
	if e.callerEnvBuilt {
		return e.callerEnvNode
	}
	e.callerEnvBuilt = true
	if e.scope.Bindings == nil {
		if len(e.scope.Vars) == 0 {
			return nil
		}
		vars := poll.MakeSlice[bytecode.EvalVar](c.poll, len(e.scope.Vars))
		for i, v := range e.scope.Vars {
			c.step()
			v.Name = c.detachEvalName(v.Name)
			vars[i] = v
		}
		e.callerEnvNode = &bytecode.EvalBindings{
			Vars:        vars,
			IsEvalOuter: true,
		}
		return e.callerEnvNode
	}
	var locals []*bytecode.EvalBindings
	var tail *bytecode.EvalBindings
	for node := e.scope.Bindings; node != nil; node = node.Parent {
		c.step()
		if node.EnvLink {
			tail = node
			break
		}
		if len(node.Vars) > 0 || node.IsVarEnv || node.CrossFunc || node.OuterFunc {
			locals = append(locals, node)
		}
		if node.CrossFunc {
			tail = node.Parent
			break
		}
	}
	cur := tail
	for _, node := range slices.Backward(locals) {
		c.step()
		if len(node.Vars) == 0 {
			cur = &bytecode.EvalBindings{
				Parent:         cur,
				Withs:          node.Withs,
				OuterWithDepth: node.OuterWithDepth,
				IsVarEnv:       node.IsVarEnv,
				CrossFunc:      node.CrossFunc,
				OuterFunc:      node.OuterFunc,
			}
			continue
		}
		vars := poll.MakeSlice[bytecode.EvalVar](c.poll, len(node.Vars))
		for j, v := range node.Vars {
			c.step()
			v.Name = c.detachEvalName(v.Name)
			v.Local = false
			v.Index = int32(j)
			vars[j] = v
		}
		cur = &bytecode.EvalBindings{
			Parent:         cur,
			Vars:           vars,
			Withs:          node.Withs,
			OuterWithDepth: node.OuterWithDepth,
			IsVarEnv:       node.IsVarEnv,
			CrossFunc:      node.CrossFunc,
			OuterFunc:      node.OuterFunc,
			EnvLink:        true,
		}
	}
	e.callerEnvNode = cur
	return cur
}

// resolve finds the variable name of the call site for the eval code f, as an upvalue of f.
func (e *evalOuter) resolve(f *fn, name string) (ref, bool) {
	v, ok := e.vars.Get(f.c.poll, &f.c.pacer, name)
	if !ok {
		return ref{}, false
	}
	b, _ := e.binds.Get(f.c.poll, &f.c.pacer, name)
	if b == nil {
		b = &binding{
			name: name,
			kind: evalBindKinds[v.Kind],
			tdz:  v.Check,
		}
		e.binds.Set(f.c.poll, &f.c.pacer, name, b)
	}
	if i, ok := f.upvalIndex(b); ok {
		return ref{
			kind:  refUpval,
			b:     b,
			index: i,
		}, true
	}
	return ref{
		kind: refUpval,
		b:    b,
		index: f.addUpval(b, bytecode.UpvalDesc{
			Local:    v.Local,
			Index:    v.Index,
			EnvDepth: v.EnvDepth,
		}),
	}, true
}

// resolveVarEnv finds the variable-environment binding for name at the call site as an upvalue of f.
func (e *evalOuter) resolveVarEnv(f *fn, name string) (ref, bool) {
	v, ok := e.vars.Get(f.c.poll, &f.c.pacer, name)
	if !ok || !v.InVarEnv {
		return ref{}, false
	}
	if v.VarLocal == v.Local && v.VarIndex == v.Index && v.VarEnvDepth == v.EnvDepth {
		return e.resolve(f, name)
	}
	b, _ := e.varBinds.Get(f.c.poll, &f.c.pacer, name)
	if b == nil {
		b = &binding{
			name: name,
			kind: bindVar,
			tdz:  v.VarCheck,
		}
		e.varBinds.Set(f.c.poll, &f.c.pacer, name, b)
	}
	if i, ok := f.upvalIndex(b); ok {
		return ref{
			kind:  refUpval,
			b:     b,
			index: i,
		}, true
	}
	return ref{
		kind: refUpval,
		b:    b,
		index: f.addUpval(b, bytecode.UpvalDesc{
			Local:    v.VarLocal,
			Index:    v.VarIndex,
			EnvDepth: v.VarEnvDepth,
		}),
	}, true
}

// pushEvalScope emits the scope that the direct evals of the code that follows declare
// their variables in.
func (f *fn) pushEvalScope() {
	f.emit(bytecode.OpEvalScope, 0, 0, 0)
	f.withDepth++
	f.evalLevel = f.withDepth
}

func (f *fn) outerWithDepthForCrossFunc() int32 {
	if f.parent != nil {
		return int32(f.parent.withDepth)
	}
	if f.eval != nil {
		return f.eval.scope.WithDepth
	}
	return 0
}

func (f *fn) isVarEnvScope(s *scope) bool {
	return s == f.varScope && !f.isScript && (f.eval == nil || f.f.Strict)
}

// ensureOuterEvalEnv ensures f captures its enclosing function's or eval call site's shared
// evalEnv as at most one upvalue, and returns that upvalue index and the enclosing EvalBindings.
func (f *fn) ensureOuterEvalEnv() (upvalIdx int32, hasUpval bool, bindings *bytecode.EvalBindings) {
	if f.outerEvalBuilt {
		return f.outerEvalEnvUpval, f.hasOuterEvalEnv, f.outerEvalBindings
	}
	f.outerEvalBuilt = true

	if f.eval != nil {
		callerNode := f.eval.callerEnvBindings(f.c)
		f.outerEvalBindings = callerNode
		if callerNode != nil && f.eval.scope.Bindings != nil {
			b := &binding{
				name: "%evalEnv",
				kind: bindPseudo,
			}
			f.outerEvalEnvBind = b
			f.outerEvalEnvUpval = f.addUpval(b, bytecode.UpvalDesc{
				EnvDepth: 1,
				Index:    -1,
			})
			f.hasOuterEvalEnv = true
		}
		return f.outerEvalEnvUpval, f.hasOuterEvalEnv, f.outerEvalBindings
	}

	if f.parent == nil {
		return 0, false, nil
	}

	if f.parent.moduleEnv {
		s := f.parent.scope
		if len(s.binds) == 0 {
			return 0, false, nil
		}
		if s.envEvalBindings == nil {
			bs := s.sortedBinds()
			vars := poll.MakeSlice[bytecode.EvalVar](f.c.poll, len(bs))
			for i, b := range bs {
				f.c.step()
				vars[i] = bytecode.EvalVar{
					Name:  f.c.detachEvalName(b.name),
					Kind:  evalVarKinds[b.kind],
					Index: b.reg,
					Check: b.tdz || b.alwaysCheck || b.kind == bindLet || b.kind == bindConst || b.kind == bindClass,
					Catch: b.catch,
				}
			}
			s.envEvalBindings = &bytecode.EvalBindings{
				Vars:    vars,
				EnvLink: true,
			}
		}
		b := &binding{
			name: "%evalEnv",
			kind: bindPseudo,
		}
		f.outerEvalEnvBind = b
		f.outerEvalEnvUpval = f.addUpval(b, bytecode.UpvalDesc{
			EnvDepth: 1,
			Index:    -1,
		})
		f.hasOuterEvalEnv = true
		f.outerEvalBindings = s.envEvalBindings
		return f.outerEvalEnvUpval, true, f.outerEvalBindings
	}

	innerReg, hasInnerReg, parentOuterUpval, hasParentOuterUpval, parentBindings := f.parent.evalEnvForChild()
	if hasInnerReg {
		f.needParentEvalEnv = true
		b := &binding{
			name: "%evalEnv",
			kind: bindPseudo,
		}
		f.outerEvalEnvBind = b
		f.outerEvalEnvUpval = f.addUpval(b, bytecode.UpvalDesc{
			Local:   true,
			Index:   innerReg,
			ByValue: true,
		})
		f.hasOuterEvalEnv = true
	} else if hasParentOuterUpval {
		b := &binding{
			name: "%evalEnv",
			kind: bindPseudo,
		}
		f.outerEvalEnvBind = b
		f.outerEvalEnvUpval = f.addUpval(b, bytecode.UpvalDesc{
			Local: false,
			Index: parentOuterUpval,
		})
		f.hasOuterEvalEnv = true
	}
	f.outerEvalBindings = parentBindings
	return f.outerEvalEnvUpval, f.hasOuterEvalEnv, f.outerEvalBindings
}

// openScopesOutermost returns f's currently open scopes ordered from outermost to innermost.
func (f *fn) openScopesOutermost() []*scope {
	var scopes []*scope
	for s := f.scope; s != nil; s = s.parent {
		f.c.step()
		scopes = append(scopes, s)
	}
	//ekuma:bounded-stdlib open scope stack is bounded by parser maxDepth
	slices.Reverse(scopes)
	return scopes
}

// evalEnvForChild prepares f's open scopes for capture by a nested function containing direct eval.
func (f *fn) evalEnvForChild() (innerReg int32, hasInnerReg bool, outerUpval int32, hasOuterUpval bool, bindings *bytecode.EvalBindings) {
	outerUpval, hasOuterUpval, curBindings := f.ensureOuterEvalEnv()
	if f.compilingModuleDecl {
		return 0, false, outerUpval, hasOuterUpval, curBindings
	}
	scopes := f.openScopesOutermost()
	firstInFn := true
	for _, s := range scopes {
		f.c.step()
		bs := s.sortedBinds()
		if len(bs) == 0 {
			continue
		}
		s.captured = true
		if !s.hasEvalEnvReg {
			f.allocEvalEnvReg(s)
		}
		if !s.hasEvalEnvDesc {
			regs := poll.MakeSlice[int32](f.c.poll, len(bs))
			vars := poll.MakeSlice[bytecode.EvalVar](f.c.poll, len(bs))
			for i, b := range bs {
				f.c.step()
				regs[i] = b.reg
				vars[i] = bytecode.EvalVar{
					Name:  f.c.detachEvalName(b.name),
					Kind:  evalVarKinds[b.kind],
					Index: int32(i),
					Check: b.tdz || b.alwaysCheck || b.kind == bindLet || b.kind == bindConst || b.kind == bindClass,
					Catch: b.catch,
				}
			}
			f.f.EvalEnvs = append(f.f.EvalEnvs, bytecode.EvalEnvDesc{
				Regs: regs,
			})
			s.evalEnvDescIdx = int32(len(f.f.EvalEnvs) - 1)
			s.hasEvalEnvDesc = true
			node := &bytecode.EvalBindings{
				Parent:   curBindings,
				Vars:     vars,
				Withs:    int32(s.withs),
				IsVarEnv: f.isVarEnvScope(s),
				EnvLink:  true,
			}
			if firstInFn && curBindings != nil {
				node.CrossFunc = true
				node.OuterFunc = f.eval == nil || f.f.Strict
				node.OuterWithDepth = f.outerWithDepthForCrossFunc()
			}
			s.envEvalBindings = node
		}
		curBindings = s.envEvalBindings
		innerReg = s.evalEnvReg
		hasInnerReg = true
		firstInFn = false
	}
	if firstInFn && curBindings != nil {
		if f.emptyEvalEnvBindings == nil {
			f.emptyEvalEnvBindings = &bytecode.EvalBindings{
				Parent:         curBindings,
				CrossFunc:      true,
				OuterFunc:      f.eval == nil || f.f.Strict,
				OuterWithDepth: f.outerWithDepthForCrossFunc(),
			}
		}
		curBindings = f.emptyEvalEnvBindings
	}
	return innerReg, hasInnerReg, outerUpval, hasOuterUpval, curBindings
}

// emitEvalEnvChain emits OpEvalEnv for each open scope of f that has bindings captured by a
// nested direct eval, from outermost to innermost.
func (f *fn) emitEvalEnvChain() {
	parentReg := int32(-1)
	tempReg := int32(-1)
	if f.hasOuterEvalEnv {
		tempReg = f.newReg()
		f.emit(bytecode.OpGetUpval, tempReg, f.outerEvalEnvUpval, 0)
		parentReg = tempReg
	}
	for _, s := range f.openScopesOutermost() {
		f.c.step()
		if !s.hasEvalEnvDesc {
			continue
		}
		f.emit(bytecode.OpEvalEnv, s.evalEnvReg, s.evalEnvDescIdx, parentReg)
		parentReg = s.evalEnvReg
	}
	if tempReg >= 0 {
		f.free(tempReg)
	}
}

// evalSite records what a direct eval at the code being compiled sees, and returns the
// index of the record.
func (f *fn) evalSite() int32 {
	if int32(f.outerWiths) > f.outerScopeDepth {
		f.outerScopeDepth = int32(f.outerWiths)
	}
	if s := f.scope; s.evalSiteValid &&
		s.evalSiteWith == f.withDepth &&
		s.evalSiteLevel == f.evalLevel &&
		s.evalSiteStrict == f.strict() &&
		s.evalSiteBindsLen == len(s.binds) {
		return s.evalSiteIdx
	}
	es := bytecode.EvalScope{
		Strict:       f.strict(),
		WithDepth:    int32(f.withDepth),
		Depth:        int32(f.withsAround()),
		HasEvalScope: f.evalScopesAround(),
	}
	for g := f; g != nil; g = g.parent {
		f.c.step()
		if g.eval != nil {
			es.NewTarget = g.eval.scope.NewTarget
			es.SuperProperty = g.eval.scope.SuperProperty
			es.SuperCall = g.eval.scope.SuperCall
			es.InFieldInit = g.eval.scope.InFieldInit
			break
		}
		if g.node == nil {
			break
		}
		if !g.node.Arrow {
			n := g.node
			es.NewTarget = true
			es.SuperProperty = n.Method || n.FieldInit || n.StaticBlock
			es.SuperCall = n.DerivedConstructor
			es.InFieldInit = n.FieldInit || n.StaticBlock
			break
		}
	}

	if f.lazyArgs != nil {
		if b, _ := f.lookupLocal("arguments"); b == f.lazyArgs {
			es.LazyArguments = true
			es.LazyArgsReg = f.lazyArgs.reg
		}
	}

	// The scope of the function f that is the variable environment of non-strict eval code,
	// which is nil for the code of the parameters.
	var varEnv *scope
	switch {
	case es.Strict:
	case f.eval != nil:
		if f.eval.scope.VarDepth > 0 {
			es.VarDepth = int32(f.withDepth) + f.eval.scope.VarDepth
		}
		es.HasVarEnv = f.eval.scope.HasVarEnv
	case f.isScript:
	default:
		// A non-strict function has the scope of OpEvalScope when it contains a direct eval.
		if f.evalLevel == 0 {
			f.c.fail(f.node, "direct eval without a variable scope")
		}
		es.VarDepth = int32(f.withDepth - f.evalLevel + 1)
		for s := f.scope; s != nil; s = s.parent {
			f.c.step()
			if s == f.varScope {
				varEnv = s
			}
		}
		es.HasVarEnv = varEnv != nil
	}

	outerUpval, hasOuterUpval, outerBindings := f.ensureOuterEvalEnv()
	curBindings := outerBindings
	scopes := f.openScopesOutermost()
	firstInFn := true
	for _, s := range scopes {
		f.c.step()
		bs := s.sortedBinds()
		if len(bs) == 0 && !f.isVarEnvScope(s) {
			continue
		}
		s.captured = true
		if s.localEvalBindings == nil {
			vars := poll.MakeSlice[bytecode.EvalVar](f.c.poll, len(bs))
			for i, b := range bs {
				f.c.step()
				vars[i] = bytecode.EvalVar{
					Name:  f.c.detachEvalName(b.name),
					Kind:  evalVarKinds[b.kind],
					Index: b.reg,
					Local: true,
					Check: b.tdz || b.alwaysCheck || b.kind == bindLet || b.kind == bindConst || b.kind == bindClass,
					Catch: b.catch,
				}
			}
			node := &bytecode.EvalBindings{
				Parent:   curBindings,
				Vars:     vars,
				Withs:    int32(s.withs),
				IsVarEnv: f.isVarEnvScope(s),
			}
			if firstInFn && curBindings != nil {
				node.CrossFunc = true
				node.OuterFunc = f.eval == nil || f.f.Strict
				node.OuterWithDepth = f.outerWithDepthForCrossFunc()
			}
			s.localEvalBindings = node
		}
		curBindings = s.localEvalBindings
		firstInFn = false
	}
	if firstInFn && curBindings != nil {
		curBindings = &bytecode.EvalBindings{
			Parent:         curBindings,
			CrossFunc:      true,
			OuterFunc:      f.eval == nil || f.f.Strict,
			OuterWithDepth: f.outerWithDepthForCrossFunc(),
		}
	}

	es.Bindings = curBindings
	es.HasEvalEnv = hasOuterUpval
	es.EvalEnvUpval = outerUpval

	f.f.EvalScopes = append(f.f.EvalScopes, es)
	idx := int32(len(f.f.EvalScopes) - 1)
	if s := f.scope; s != nil {
		s.evalSiteIdx = idx
		s.evalSiteWith = f.withDepth
		s.evalSiteLevel = f.evalLevel
		s.evalSiteStrict = es.Strict
		s.evalSiteBindsLen = len(s.binds)
		s.evalSiteValid = true
	}
	return idx
}

func (c *compiler) compileEval(es *bytecode.EvalScope) *bytecode.Func {
	prog := c.prog
	f := c.newFn(nil, nil, "")
	ev := &evalOuter{
		scope: es,
	}
	if es.Bindings != nil {
		flattenEvalBindings(c, es, &ev.vars)
	} else {
		for i := range es.Vars {
			c.step()
			ev.vars.Set(c.poll, &c.pacer, es.Vars[i].Name, &es.Vars[i])
		}
	}
	f.eval = ev
	c.evalOuter = ev
	c.evalCode = true
	c.resolveProgram(prog, nil, false, true)
	f.f.Strict = prog.Strict
	f.f.IsArrow = true
	f.f.IsEval = true
	f.anyMutated = prog.Scope.ContainsDirectEval

	// The eval code of an indirect eval sees no call site, and its this is the one it is called with.
	if _, ok := ev.vars.Get(c.poll, &c.pacer, "this"); !ok {
		this := f.declare("this", bindPseudo)
		f.emit(bytecode.OpLoadThis, this.reg, 0, 0)
	}
	f.completion = f.newReg()
	f.emit(bytecode.OpLoadUndef, f.completion, 0, 0)
	f.allocEvalEnvReg(f.scope)

	// EvalDeclarationInstantiation. Strict eval code has a variable environment of its own,
	// whose variables are registers. The variables of other eval code live in the variable
	// environment of the call site.
	strict := prog.Strict
	var varNames []string
	var varSet poll.StringSet[string]
	var lexicals []*binding
	// annexBOnly holds the hoisted names of block-level functions that are not also var names.
	var annexBOnly poll.StringSet[string]
	for _, d := range prog.Scope.Decls {
		c.step()
		switch d.Kind {
		case ast.DeclVar:
			varNames = poll.Append(c.poll, varNames, d.Name)
			varSet.Add(c.poll, &c.pacer, d.Name)
		case ast.DeclAnnexBVar:
			if strict {
				break
			}
			// A catch parameter does not stop the hoisting (Annex B.3.4).
			if v, ok := ev.vars.Get(c.poll, &c.pacer, d.Name); ok && v.BlocksVar {
				break
			}
			ev.hoisted.Add(c.poll, &c.pacer, d.Name)
			if !varSet.Has(c.poll, &c.pacer, d.Name) {
				annexBOnly.Add(c.poll, &c.pacer, d.Name)
				varNames = poll.Append(c.poll, varNames, d.Name)
				varSet.Add(c.poll, &c.pacer, d.Name)
			}
		case ast.DeclFunction:
		case ast.DeclLet, ast.DeclConst, ast.DeclClass:
			kind := bindLet
			switch d.Kind {
			case ast.DeclConst:
				kind = bindConst
			case ast.DeclClass:
				kind = bindClass
			}
			lb := f.declare(d.Name, kind)
			lb.id = c.resolved.bindingOf(prog.Scope, d.Name, false)
			lb.tdz = true
			lexicals = poll.Append(c.poll, lexicals, lb)
		}
	}
	funcs, funcOrder := declaredFunctions(c, prog.Scope.Decls)
	if !strict {
		for _, d := range prog.Scope.Decls {
			c.step()
			if d.Kind != ast.DeclVar && d.Kind != ast.DeclFunction {
				continue
			}
			if v, ok := ev.vars.Get(c.poll, &c.pacer, d.Name); ok && v.BlocksVar {
				c.failAt(d.Pos, "identifier '%s' has already been declared", d.Name)
			}
		}
	}

	switch {
	case strict:
		for _, name := range funcOrder {
			c.step()
			b := f.declare(name, bindVar)
			b.id = c.resolved.bindingOf(prog.Scope, name, false)
		}
		for _, name := range varNames {
			c.step()
			b := f.declare(name, bindVar)
			b.id = c.resolved.bindingOf(prog.Scope, name, false)
		}
		f.f.NumClear = int(f.top)
		for _, lb := range lexicals {
			c.step()
			f.emit(bytecode.OpLoadTDZ, lb.reg, 0, 0)
		}
		for _, name := range funcOrder {
			c.step()
			fb, _ := f.lookupLocal(name)
			fnNode, _ := funcs.Get(c.poll, &c.pacer, name)
			f.closure(fnNode, fb.reg, identWTF8(name))
		}
	case es.VarDepth == 0:
		f.f.NumClear = int(f.top)
		f.checkGlobalVars(prog.Scope.Decls, &funcs, funcOrder)
		for _, lb := range lexicals {
			c.step()
			f.emit(bytecode.OpLoadTDZ, lb.reg, 0, 0)
		}
		for _, name := range funcOrder {
			c.step()
			t := f.newReg()
			fnNode, _ := funcs.Get(c.poll, &c.pacer, name)
			f.closure(fnNode, t, identWTF8(name))
			f.emit(bytecode.OpDeclareGlobalVar, f.key(identWTF8(name)), bytecode.GlobalVarFunc|bytecode.GlobalVarDeletable, t)
			f.free(t)
		}
		for _, name := range varNames {
			c.step()
			if _, ok := funcs.Get(c.poll, &c.pacer, name); !ok && !annexBOnly.Has(c.poll, &c.pacer, name) {
				f.emit(bytecode.OpDeclareGlobalVar, f.key(identWTF8(name)), bytecode.GlobalVarDeletable, -1)
			}
		}
		for _, name := range varNames {
			c.step()
			if _, ok := funcs.Get(c.poll, &c.pacer, name); !ok && annexBOnly.Has(c.poll, &c.pacer, name) {
				f.declareAnnexBGlobal(name, bytecode.GlobalVarDeletable)
			}
		}
	default:
		f.f.NumClear = int(f.top)
		for _, lb := range lexicals {
			c.step()
			f.emit(bytecode.OpLoadTDZ, lb.reg, 0, 0)
		}
		for _, name := range funcOrder {
			c.step()
			t := f.newReg()
			fnNode, _ := funcs.Get(c.poll, &c.pacer, name)
			f.closure(fnNode, t, identWTF8(name))
			f.storeEvalVar(name, t)
			f.free(t)
		}
		for _, name := range varNames {
			c.step()
			if _, ok := funcs.Get(c.poll, &c.pacer, name); ok {
				continue
			}
			if v, ok := ev.vars.Get(c.poll, &c.pacer, name); ok && v.InVarEnv {
				continue
			}
			f.emit(bytecode.OpDeclareEvalVar, f.key(identWTF8(name)), es.VarDepth, -1)
		}
	}

	f.stmts(prog.Body)
	f.emit(bytecode.OpReturn, f.completion, 0, 0)
	return f.finish()
}

// storeEvalVar emits the assignment of the register src to the variable name of the variable
// environment of the non-strict eval code f, which a scope of OpEvalScope holds unless the
// variable is one of the call site, and declares the variable when it is not.
func (f *fn) storeEvalVar(name string, src int32) {
	if r, ok := f.eval.resolveVarEnv(f, name); ok {
		if r.needsCheck() {
			f.checkTDZ(r, name)
		}
		f.emit(bytecode.OpSetUpval, src, r.index, 0)
		return
	}
	f.emit(bytecode.OpDeclareEvalVar, f.key(identWTF8(name)), int32(f.withDepth)+f.eval.scope.VarDepth, src)
}

// failAt aborts the compilation with an error at the byte offset pos.
func (c *compiler) failAt(pos int32, format string, args ...any) {
	c.fail(&ast.Identifier{
		StartOff: pos,
		EndOff:   pos,
	}, format, args...)
}

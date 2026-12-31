// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package compiler

import (
	"github.com/hajimehoshi/ekuma/internal/ast"
	"github.com/hajimehoshi/ekuma/internal/poll"
)

// BindingID uniquely identifies a statically resolved binding within a compilation unit.
// Zero represents an unresolved, global, or dynamically shadowed reference.
type BindingID uint32

// NoBinding indicates no statically resolved binding.
const NoBinding BindingID = 0

type bindingFlag uint16

const (
	bfAssigned bindingFlag = 1 << iota
	bfNestedAssigned
	bfCaptured
	bfDynamic
	bfRedeclared
	bfModule
	bfArgsMutated
	bfEarlyCaptured
	bfParamPending
)

type funcInfo struct {
	nameBinding     BindingID
	argsBinding     BindingID
	hasParamExprs   bool
	needsArgs       bool
	hasNestedFuncs  bool
	ownEvalInParams bool
	ownEvalInBody   bool
	anyEvalInParams bool
	arrowDirectEval bool
}

type resolvedBinding struct {
	name    string
	kind    bindKind
	fnDepth int32
	flags   bindingFlag
	prev    BindingID
}

type scopeDeclKey struct {
	scope *ast.Scope
	name  string
	param bool
}

type resScope struct {
	parent        int32
	fnDepth       int32
	first         int32
	count         int32
	markedDynamic bool
}

type resLink struct {
	name string
	prev BindingID
	id   BindingID
}

// scopeTable holds pre-codegen lexical and var binding resolution results for one compilation.
// Storage is pooled inside scratch and trimmed between compilations.
type scopeTable struct {
	bindings []resolvedBinding
	refs     map[*ast.Identifier]BindingID
	decls    polledScopeDeclMap
	funcs    map[*ast.Function]funcInfo

	// Transient resolution state, cleared at the end of resolveProgram.
	active   poll.StringMap[string, BindingID]
	links    []resLink
	scopes   []resScope
	refsPeak int

	poll  poll.Poller
	pacer *poll.Pacer
}

func (t *scopeTable) refOf(id *ast.Identifier) BindingID {
	if t == nil || len(t.refs) == 0 {
		return NoBinding
	}
	return t.refs[id]
}

func (t *scopeTable) bindingOf(sc *ast.Scope, name string, param bool) BindingID {
	if t == nil || sc == nil || t.decls.len() == 0 {
		return NoBinding
	}
	return t.decls.get(t.poll, t.pacer, scopeDeclKey{
		scope: sc,
		name:  name,
		param: param,
	})
}

func (t *scopeTable) funcInfoOf(fn *ast.Function) funcInfo {
	if t == nil || fn == nil || len(t.funcs) == 0 {
		return funcInfo{}
	}
	return t.funcs[fn]
}

func (t *scopeTable) isCaptured(id BindingID) bool {
	if t == nil || id == NoBinding || uint64(id) >= uint64(len(t.bindings)) {
		return false
	}
	return t.bindings[id].flags&bfCaptured != 0
}

func (t *scopeTable) isOtherCodeAssigned(id BindingID) bool {
	if t == nil || id == NoBinding || uint64(id) >= uint64(len(t.bindings)) {
		return false
	}
	return t.bindings[id].flags&(bfNestedAssigned|bfDynamic|bfArgsMutated) != 0
}

func (t *scopeTable) isMutated(id BindingID) bool {
	if t == nil || id == NoBinding || uint64(id) >= uint64(len(t.bindings)) {
		return false
	}
	return t.bindings[id].flags&(bfAssigned|bfNestedAssigned|bfDynamic|bfRedeclared|bfArgsMutated) != 0
}

func (t *scopeTable) isAssignedOrRedeclared(id BindingID) bool {
	if t == nil || id == NoBinding || uint64(id) >= uint64(len(t.bindings)) {
		return false
	}
	return t.bindings[id].flags&(bfAssigned|bfRedeclared|bfDynamic) != 0
}

func (t *scopeTable) isEarlyCaptured(id BindingID) bool {
	if t == nil || id == NoBinding || uint64(id) >= uint64(len(t.bindings)) {
		return false
	}
	return t.bindings[id].flags&bfEarlyCaptured != 0
}

// resolveProgram walks prog once before bytecode emission to assign dense BindingIDs,
// resolve identifier references, and compute per-binding mutation, capture, and dynamic-scope flags.
func (c *compiler) resolveProgram(prog *ast.Program, dynamic *ast.Function, isModule, isEval bool) {
	t := &c.scratch.resolved
	t.bindings = append(t.bindings[:0], resolvedBinding{})
	t.links = t.links[:0]
	t.scopes = t.scopes[:0]
	t.poll = c.poll
	t.pacer = &c.pacer
	c.resolved = t
	if prog == nil {
		return
	}

	r := scopeResolver{
		c:        c,
		t:        t,
		dynamic:  dynamic,
		isModule: isModule,
		isEval:   isEval,
	}
	if isModule && prog.Scope != nil {
		r.pushScope(0)
		for _, d := range prog.Scope.Decls {
			c.step()
			kind := declBindKind(d.Kind, true)
			flags := bfModule
			if prog.Scope.ContainsDirectEval {
				flags |= bfDynamic | bfAssigned | bfCaptured
			}
			r.declare(prog.Scope, d.Name, kind, false, 0, flags)
		}
		// Module body runs at fnDepth 1 (parent is the module env at fnDepth 0).
		r.fnDepth = 1
		for _, s := range prog.Body {
			c.step()
			r.walk(s)
		}
		r.fnDepth = 0
		r.popScope()
	} else {
		// In script and eval top-level code, global declarations are not local registers,
		// except lexical/strict bindings in eval. Functions nested in scripts/eval still
		// resolve their own lexical and var scopes accurately.
		if isEval && prog.Scope != nil {
			r.pushScope(0)
			for _, d := range prog.Scope.Decls {
				c.step()
				switch d.Kind {
				case ast.DeclLet, ast.DeclConst, ast.DeclClass, ast.DeclUsing, ast.DeclAwaitUsing:
					flags := bfDynamic
					r.declare(prog.Scope, d.Name, declBindKind(d.Kind, false), false, 0, flags)
				case ast.DeclVar, ast.DeclFunction:
					if prog.Strict {
						r.declare(prog.Scope, d.Name, bindVar, false, 0, bfDynamic)
					}
				}
			}
			for _, s := range prog.Body {
				c.step()
				r.walk(s)
			}
			r.popScope()
		} else {
			for _, s := range prog.Body {
				c.step()
				r.walk(s)
			}
		}
	}
	poll.Clear(c.poll, t.links)
	t.links = t.links[:0]
	t.scopes = t.scopes[:0]
}

func declBindKind(k ast.DeclKind, isModule bool) bindKind {
	switch k {
	case ast.DeclVar, ast.DeclParam, ast.DeclAnnexBVar:
		return bindVar
	case ast.DeclFunction:
		if isModule {
			return bindVar
		}
		return bindLet
	case ast.DeclConst, ast.DeclUsing, ast.DeclAwaitUsing:
		return bindConst
	case ast.DeclClass:
		return bindClass
	case ast.DeclImport:
		return bindImport
	default:
		return bindLet
	}
}

type scopeResolver struct {
	c               *compiler
	t               *scopeTable
	dynamic         *ast.Function
	isModule        bool
	isEval          bool
	fnDepth         int32
	withDepth       int32
	directEvalCount int32
	inParams        bool
	curInfo         *funcInfo
	declFunc        *ast.Function
}

func (r *scopeResolver) pushScope(fnDepth int32) {
	parent := int32(len(r.t.scopes) - 1)
	r.t.scopes = poll.Append(r.c.poll, r.t.scopes, resScope{
		parent:  parent,
		fnDepth: fnDepth,
		first:   int32(len(r.t.links)),
	})
}

func (r *scopeResolver) popScope() {
	sc := r.t.scopes[len(r.t.scopes)-1]
	r.t.scopes = r.t.scopes[:len(r.t.scopes)-1]
	for i := len(r.t.links) - 1; i >= int(sc.first); i-- {
		r.c.step()
		lnk := r.t.links[i]
		if lnk.prev == NoBinding {
			r.t.active.Delete(r.c.poll, &r.c.pacer, lnk.name)
		} else {
			r.t.active.Set(r.c.poll, &r.c.pacer, lnk.name, lnk.prev)
		}
	}
	poll.Clear(r.c.poll, r.t.links[sc.first:])
	r.t.links = r.t.links[:sc.first]
}

func (r *scopeResolver) declare(astScope *ast.Scope, name string, kind bindKind, param bool, fnDepth int32, flags bindingFlag) BindingID {
	key := scopeDeclKey{
		scope: astScope,
		name:  name,
		param: param,
	}
	if astScope != nil {
		if existing := r.t.decls.get(r.c.poll, &r.c.pacer, key); existing != NoBinding {
			r.t.bindings[existing].flags |= flags
			return existing
		}
	}
	prev, _ := r.t.active.Get(r.c.poll, &r.c.pacer, name)
	id := BindingID(len(r.t.bindings))
	r.t.bindings = poll.Append(r.c.poll, r.t.bindings, resolvedBinding{
		name:    name,
		kind:    kind,
		fnDepth: fnDepth,
		flags:   flags,
		prev:    prev,
	})
	r.t.active.Set(r.c.poll, &r.c.pacer, name, id)
	r.t.links = poll.Append(r.c.poll, r.t.links, resLink{
		name: name,
		prev: prev,
		id:   id,
	})
	sc := &r.t.scopes[len(r.t.scopes)-1]
	sc.count++
	sc.markedDynamic = false
	if astScope != nil {
		r.t.decls.set(r.c.poll, &r.c.pacer, key, id)
	}
	return id
}

func (r *scopeResolver) declareLexicalScope(sc *ast.Scope) bool {
	if sc == nil || len(sc.Decls) == 0 {
		return false
	}
	r.pushScope(r.fnDepth)
	for _, d := range sc.Decls {
		r.c.step()
		switch d.Kind {
		case ast.DeclFunction:
			// Sloppy-mode Annex B.3.3 assigns a block function to the enclosing var binding.
			prev, _ := r.t.active.Get(r.c.poll, &r.c.pacer, d.Name)
			for ; prev != NoBinding && r.t.bindings[prev].fnDepth == r.fnDepth; prev = r.t.bindings[prev].prev {
				r.c.step()
				if r.t.bindings[prev].kind == bindVar {
					r.t.bindings[prev].flags |= bfAssigned
					break
				}
			}
			r.declare(sc, d.Name, declBindKind(d.Kind, false), false, r.fnDepth, 0)
		case ast.DeclLet, ast.DeclConst, ast.DeclClass, ast.DeclUsing, ast.DeclAwaitUsing, ast.DeclCatchParam:
			r.declare(sc, d.Name, declBindKind(d.Kind, false), false, r.fnDepth, 0)
		}
	}
	if sc.ContainsDirectEval {
		r.markAllOpenDynamic()
	}
	return true
}

func (r *scopeResolver) markAllOpenDynamic() {
	for i := len(r.t.scopes) - 1; i >= 0; i-- {
		r.c.step()
		sc := &r.t.scopes[i]
		if sc.markedDynamic {
			break
		}
		end := int(sc.first) + int(sc.count)
		for j := int(sc.first); j < end; j++ {
			r.c.step()
			if id := r.t.links[j].id; id != NoBinding {
				r.t.bindings[id].flags |= bfDynamic | bfAssigned | bfCaptured
			}
		}
		sc.markedDynamic = true
	}
}

func (r *scopeResolver) markAssigned(id *ast.Identifier) {
	bid, _ := r.t.active.Get(r.c.poll, &r.c.pacer, id.Name)
	if bid == NoBinding {
		return
	}
	b := &r.t.bindings[bid]
	b.flags |= bfAssigned
	if r.withDepth > 0 {
		b.flags |= bfDynamic
	}
	if r.fnDepth > b.fnDepth {
		if !(b.flags&bfModule != 0 && r.fnDepth == 1) {
			b.flags |= bfCaptured | bfNestedAssigned
		}
	}
}

func (r *scopeResolver) markPatternAssigned(p ast.Pattern) {
	if isNil(p) {
		return
	}
	r.c.patternNames(p, func(id *ast.Identifier) {
		r.markAssigned(id)
	})
}

func (r *scopeResolver) recordRef(id *ast.Identifier) {
	bid, _ := r.t.active.Get(r.c.poll, &r.c.pacer, id.Name)
	if bid == NoBinding {
		return
	}
	b := &r.t.bindings[bid]
	if r.fnDepth > b.fnDepth {
		if !(b.flags&bfModule != 0 && r.fnDepth == 1) {
			b.flags |= bfCaptured
			if b.flags&bfParamPending != 0 {
				b.flags |= bfEarlyCaptured
			}
		}
	}
	if r.withDepth > 0 {
		b.flags |= bfDynamic
		return
	}
	setPolledMap(r.c.poll, &r.t.refs, id, bid)
}

func (r *scopeResolver) walk(n ast.Node) {
	r.c.walk(n, r.visit)
}

func (r *scopeResolver) visit(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.Identifier:
		r.recordRef(n)
		return false

	case *ast.FuncDecl:
		prev := r.declFunc
		r.declFunc = n.Func
		r.walk(n.Func)
		r.declFunc = prev
		return false

	case *ast.Function:
		r.visitFunction(n)
		return false

	case *ast.Class:
		for _, d := range n.Decorators {
			r.c.step()
			r.walk(d)
		}
		pushed := r.declareLexicalScope(n.Scope)
		r.walk(n.Super)
		for i := range n.Members {
			r.c.step()
			m := &n.Members[i]
			for _, d := range m.Decorators {
				r.c.step()
				r.walk(d)
			}
			if m.Computed {
				r.walk(m.Key)
			}
			if m.Value != nil {
				r.walk(m.Value)
			}
		}
		if pushed {
			r.popScope()
		}
		return false

	case *ast.BlockStmt:
		pushed := r.declareLexicalScope(n.Scope)
		for _, s := range n.Body {
			r.c.step()
			r.walk(s)
		}
		if pushed {
			r.popScope()
		}
		return false

	case *ast.ForStmt:
		pushed := r.declareLexicalScope(n.Scope)
		r.walk(n.Init)
		r.walk(n.Test)
		r.walk(n.Update)
		r.walk(n.Body)
		if pushed {
			r.popScope()
		}
		return false

	case *ast.ForInStmt:
		pushed := r.declareLexicalScope(n.Scope)
		if n.Decl != nil {
			if n.Decl.Kind == ast.DeclVar {
				for i := range n.Decl.Decls {
					r.c.step()
					r.markPatternAssigned(n.Decl.Decls[i].Target)
				}
			}
			r.walk(n.Decl)
		}
		if n.Target != nil {
			r.markPatternAssigned(n.Target)
			r.walk(n.Target)
		}
		r.walk(n.Right)
		r.walk(n.Body)
		if pushed {
			r.popScope()
		}
		return false

	case *ast.ForOfStmt:
		pushed := r.declareLexicalScope(n.Scope)
		if n.Decl != nil {
			if n.Decl.Kind == ast.DeclVar {
				for i := range n.Decl.Decls {
					r.c.step()
					r.markPatternAssigned(n.Decl.Decls[i].Target)
				}
			}
			r.walk(n.Decl)
		}
		if n.Target != nil {
			r.markPatternAssigned(n.Target)
			r.walk(n.Target)
		}
		r.walk(n.Right)
		r.walk(n.Body)
		if pushed {
			r.popScope()
		}
		return false

	case *ast.SwitchStmt:
		r.walk(n.Discriminant)
		pushed := r.declareLexicalScope(n.Scope)
		for i := range n.Cases {
			r.c.step()
			r.walk(n.Cases[i].Test)
			for _, s := range n.Cases[i].Body {
				r.c.step()
				r.walk(s)
			}
		}
		if pushed {
			r.popScope()
		}
		return false

	case *ast.TryStmt:
		r.walk(n.Block)
		if n.Handler != nil {
			pushed := r.declareLexicalScope(n.CatchScope)
			r.walk(n.Param)
			r.walk(n.Handler)
			if pushed {
				r.popScope()
			}
		}
		if n.Finalizer != nil {
			r.walk(n.Finalizer)
		}
		return false

	case *ast.WithStmt:
		r.walk(n.Object)
		r.withDepth++
		r.walk(n.Body)
		r.withDepth--
		return false

	case *ast.CallExpr:
		if !n.Optional {
			if id, ok := n.Callee.(*ast.Identifier); ok && id.Name == "eval" {
				r.directEvalCount++
				if r.curInfo != nil {
					if r.inParams {
						r.curInfo.ownEvalInParams = true
					} else {
						r.curInfo.ownEvalInBody = true
					}
				}
				r.markAllOpenDynamic()
			}
		}
		return true

	case *ast.AssignExpr:
		r.markPatternAssigned(n.Target)
		return true

	case *ast.UpdateExpr:
		if id, ok := n.Arg.(*ast.Identifier); ok {
			r.markAssigned(id)
		}
		return true

	case *ast.VarDecl:
		if n.Kind == ast.DeclVar {
			for i := range n.Decls {
				r.c.step()
				if n.Decls[i].Init != nil {
					r.markPatternAssigned(n.Decls[i].Target)
				}
			}
		}
		return true
	}
	return true
}

func (r *scopeResolver) visitFunction(n *ast.Function) {
	var fi funcInfo
	prevInfo := r.curInfo
	if prevInfo != nil {
		prevInfo.hasNestedFuncs = true
		if n.Arrow && n.HasDirectEval {
			prevInfo.arrowDirectEval = true
		}
	}
	r.curInfo = &fi
	prevInParams := r.inParams
	r.fnDepth++
	defer func() {
		setPolledMap(r.c.poll, &r.t.funcs, n, fi)
		r.curInfo = prevInfo
		r.inParams = prevInParams
		r.fnDepth--
	}()

	hasParamExprs := r.c.hasParamExprs(n)
	needsArgs := hasParamExprs || !bodyDeclaresArguments(r.c, n)
	fi.hasParamExprs = hasParamExprs
	fi.needsArgs = needsArgs

	hasNameScope := n.Name != nil && n != r.declFunc && n != r.dynamic
	if hasNameScope {
		r.pushScope(r.fnDepth)
		fi.nameBinding = r.declare(nil, n.Name.Name, bindFuncName, false, r.fnDepth, 0)
	}

	sc := n.Scope
	r.pushScope(r.fnDepth)
	var paramFlags bindingFlag
	if !n.Arrow && needsArgs && n.UsesArguments && mappedArguments(n) != 0 {
		paramFlags |= bfArgsMutated
	}
	if !n.SimpleParams {
		paramFlags |= bfParamPending
	}
	var paramNames poll.StringSet[string]
	if sc != nil {
		for _, d := range sc.Decls {
			r.c.step()
			if d.Kind == ast.DeclParam {
				r.declare(sc, d.Name, bindVar, true, r.fnDepth, paramFlags)
				paramNames.Add(r.c.poll, &r.c.pacer, d.Name)
			}
		}
	}
	if !n.Arrow && needsArgs && (n.UsesArguments || n.HasDirectEval && !n.FieldInit && !n.StaticBlock) && !paramNames.Has(r.c.poll, &r.c.pacer, "arguments") {
		fi.argsBinding = r.declare(nil, "arguments", bindVar, true, r.fnDepth, 0)
	}
	if sc != nil && sc.ContainsDirectEval {
		r.markAllOpenDynamic()
	}
	r.inParams = true
	evalBefore := r.directEvalCount
	for _, p := range n.Params {
		r.c.step()
		r.walk(p)
		if !n.SimpleParams && sc != nil {
			r.c.patternNames(p, func(id *ast.Identifier) {
				if pid := r.t.bindingOf(sc, id.Name, true); pid != NoBinding {
					r.t.bindings[pid].flags &^= bfParamPending
				}
			})
		}
	}
	fi.anyEvalInParams = r.directEvalCount > evalBefore
	r.inParams = false

	if sc != nil {
		if hasParamExprs {
			r.pushScope(r.fnDepth)
		}
		for _, d := range sc.Decls {
			r.c.step()
			switch d.Kind {
			case ast.DeclParam:
				continue
			case ast.DeclAnnexBVar:
				if paramNames.Has(r.c.poll, &r.c.pacer, d.Name) {
					continue
				}
				if !n.Arrow && needsArgs && d.Name == "arguments" {
					if fi.argsBinding == NoBinding {
						continue
					}
					r.t.bindings[fi.argsBinding].flags |= bfRedeclared
					if !hasParamExprs {
						r.t.decls.set(r.c.poll, &r.c.pacer, scopeDeclKey{
							scope: sc,
							name:  d.Name,
							param: false,
						}, fi.argsBinding)
						continue
					}
				}
				r.declare(sc, d.Name, bindVar, false, r.fnDepth, 0)
			case ast.DeclVar, ast.DeclFunction:
				if paramNames.Has(r.c.poll, &r.c.pacer, d.Name) {
					if pid := r.t.bindingOf(sc, d.Name, true); pid != NoBinding {
						r.t.bindings[pid].flags |= bfRedeclared
					}
					if !hasParamExprs {
						r.t.decls.set(r.c.poll, &r.c.pacer, scopeDeclKey{
							scope: sc,
							name:  d.Name,
							param: false,
						}, r.t.bindingOf(sc, d.Name, true))
						continue
					}
				} else if fi.argsBinding != NoBinding && d.Name == "arguments" && d.Kind == ast.DeclVar {
					r.t.bindings[fi.argsBinding].flags |= bfRedeclared
					if !hasParamExprs {
						r.t.decls.set(r.c.poll, &r.c.pacer, scopeDeclKey{
							scope: sc,
							name:  d.Name,
							param: false,
						}, fi.argsBinding)
						continue
					}
				}
				r.declare(sc, d.Name, bindVar, false, r.fnDepth, 0)
			case ast.DeclLet, ast.DeclConst, ast.DeclClass, ast.DeclUsing, ast.DeclAwaitUsing:
				r.declare(sc, d.Name, declBindKind(d.Kind, false), false, r.fnDepth, 0)
			}
		}
		if sc.ContainsDirectEval {
			r.markAllOpenDynamic()
		}
	}

	for _, s := range n.Body {
		r.c.step()
		r.walk(s)
	}
	r.walk(n.ExprBody)

	if sc != nil && hasParamExprs {
		r.popScope()
	}
	r.popScope()
	if hasNameScope {
		r.popScope()
	}
}

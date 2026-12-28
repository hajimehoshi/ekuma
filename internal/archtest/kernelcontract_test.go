// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// shortKernelGuardedEdges lists audited PaceShort kernel -> callee edges where the caller
// guarantees a statically bounded or non-polling path before delegating.
var shortKernelGuardedEdges = map[string]string{
	quietPath + ".ArrayAtKernel -> " + storagePath + ".Element":                                          "guarded by ObjectKind(o) == KindArray (never enters TypedArray BigInt path)",
	quietPath + ".ArraySliceKernel0 -> (" + quietPath + ".Context).CopyElementRange":                     "guarded by n <= int64(poll.AllocLimit[heap.Value]())",
	quietPath + ".ArraySliceKernel2 -> (" + quietPath + ".Context).CopyElementRange":                     "guarded by j-i <= int64(poll.AllocLimit[heap.Value]())",
	quietPath + ".DateToStringKernel -> (" + quietPath + ".Context).newString":                           "guarded by len(name) <= 64 (formatted date string is << poll.Chunk)",
	quietPath + ".DateToUTCStringKernel -> (" + quietPath + ".Context).newString":                        "literal \"Invalid Date\" is << poll.Chunk",
	quietPath + ".NumberToStringKernel1 -> (" + quietPath + ".Context).newString":                        "numconv.NumberToRadixString output is <= 1077 bytes (<< poll.Chunk)",
	quietPath + ".StringIteratorStep -> (" + quietPath + ".Context).newString":                           "single UTF-16 code point is <= 4 bytes (<< poll.Chunk)",
	storagePath + ".ObjectRemoveFirstElementInPlace -> (*" + storagePath + ".Object).removeFirstElement": "passes resize=false so reallocElems is unreachable",
	storagePath + ".ObjectRemoveLastElementInPlace -> (*" + storagePath + ".Object).removeLastElement":   "passes resize=false so reallocElems is unreachable",
}

// validateKnownPolledEdges lists pre-existing transitive polling edges from *_validate.go files
// into shared heap helpers. Keep this map minimal and shrink it as those helpers gain unpolled
// modes; entries are verified non-stale.
var validateKnownPolledEdges = map[string]string{
	"(*" + enginePath + ".ExecutionContext).checkObjectAppend -> " + storagePath + ".ObjectInheritsNoIndex": "pre-existing: ObjectInheritsNoIndex polls via PollerPollAtIndex",
	"(*" + enginePath + ".ExecutionContext).checkSimpleCtorInstance -> (*" + storagePath + ".Shape).With":   "pre-existing: Shape.With uses &s.space.Poller",
	"(*" + storagePath + ".RealmPart).CheckGlobalCache -> (*" + storagePath + ".RealmPart).canCacheShape":   "pre-existing: canCacheShape paces with &r.Poller",
	"(*" + storagePath + ".RealmPart).canCacheObject -> (*" + storagePath + ".RealmPart).canCacheShape":     "pre-existing: canCacheShape paces with &r.Poller",
	"(*" + storagePath + ".RealmPart).checkArrayProtoPlain -> " + storagePath + ".ObjectInheritsNoIndex":    "pre-existing: ObjectInheritsNoIndex polls via PollerPollAtIndex",
	"(*" + storagePath + ".RealmPart).checkCacheEntry -> (*" + storagePath + ".RealmPart).canCacheShape":    "pre-existing: canCacheShape paces with &r.Poller",
	storagePath + ".RealmCheckPlainArrayIteration -> " + storagePath + ".SpaceArrayIterationUnmodified":     "pre-existing: SpaceNoArrayIteratorReturn polls via PollerPollAtIndex",
}

type noPollViolation struct {
	root      string
	forbidden string
	chain     []string
}

type noPollConfig struct {
	// forbidDebtAccounting rejects sub-interval ChargeAlloc / ChargeWork / Flush calls.
	forbidDebtAccounting bool
	// guardedEdges exempts specific "caller -> callee" edges after verifying the caller
	// references poll.AllocLimit.
	guardedEdges map[string]string
}

type contractNodeKey struct {
	fn            *types.Func
	noopMask      uint64
	boundedParams uint64
	boundedPoller bool
}

type contractFuncDecl struct {
	pkg *checkedPackage
	fn  *ast.FuncDecl
}

func contractCalleeIdent(expr ast.Expr) *ast.Ident {
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return e
	case *ast.SelectorExpr:
		return e.Sel
	case *ast.IndexExpr:
		return contractCalleeIdent(e.X)
	case *ast.IndexListExpr:
		return contractCalleeIdent(e.X)
	}
	return nil
}

func contractBlockAlwaysReturns(b *ast.BlockStmt) bool {
	if b == nil {
		return false
	}
	for _, stmt := range b.List {
		switch s := stmt.(type) {
		case *ast.ReturnStmt:
			return true
		case *ast.BlockStmt:
			if contractBlockAlwaysReturns(s) {
				return true
			}
		case *ast.IfStmt:
			if elseBlock, ok := s.Else.(*ast.BlockStmt); ok && contractBlockAlwaysReturns(s.Body) && contractBlockAlwaysReturns(elseBlock) {
				return true
			}
		}
	}
	return false
}

// analyzeNoPollRoots checks that none of roots can transitively invoke a forbidden polling
// primitive without passing poll.Bounded, nil, or poll.Noop.
func analyzeNoPollRoots(t *testing.T, prog *program, roots []*types.Func, cfg noPollConfig) []noPollViolation {
	t.Helper()

	decls := map[*types.Func]*contractFuncDecl{}
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		for _, file := range p.files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				fobj, ok := p.info.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				decls[fobj.Origin()] = &contractFuncDecl{
					pkg: p,
					fn:  fn,
				}
			}
		}
	}

	var (
		pollPkg            *types.Package
		pollerIfaceObj     *types.TypeName
		modeIfaceObj       *types.TypeName
		noopTypeObj        *types.TypeName
		activeTypeObj      *types.TypeName
		boundedVarObj      *types.Var
		enabledFuncObj     *types.Func
		allocLimitFuncObj  *types.Func
		pollerPollMethod   *types.Func
		modePollMethod     *types.Func
		allocChargerMethod *types.Func
	)
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if p.path == modulePath+"/internal/poll" {
			pollPkg = p.pkg
			if obj, ok := p.pkg.Scope().Lookup("Poller").(*types.TypeName); ok {
				pollerIfaceObj = obj
				if iface, ok := obj.Type().Underlying().(*types.Interface); ok {
					for m := range iface.Methods() {
						if m.Name() == "Poll" {
							pollerPollMethod = m.Origin()
						}
					}
				}
			}
			if obj, ok := p.pkg.Scope().Lookup("Mode").(*types.TypeName); ok {
				modeIfaceObj = obj
				if iface, ok := obj.Type().Underlying().(*types.Interface); ok {
					for m := range iface.Methods() {
						if m.Name() == "Poll" {
							modePollMethod = m.Origin()
						}
					}
				}
			}
			if obj, ok := p.pkg.Scope().Lookup("Noop").(*types.TypeName); ok {
				noopTypeObj = obj
			}
			if obj, ok := p.pkg.Scope().Lookup("Active").(*types.TypeName); ok {
				activeTypeObj = obj
			}
			if obj, ok := p.pkg.Scope().Lookup("Bounded").(*types.Var); ok {
				boundedVarObj = obj
			}
			if obj, ok := p.pkg.Scope().Lookup("Enabled").(*types.Func); ok {
				enabledFuncObj = obj.Origin()
			}
			if obj, ok := p.pkg.Scope().Lookup("AllocLimit").(*types.Func); ok {
				allocLimitFuncObj = obj.Origin()
			}
			if obj, ok := p.pkg.Scope().Lookup("AllocCharger").(*types.TypeName); ok {
				if iface, ok := obj.Type().Underlying().(*types.Interface); ok {
					for m := range iface.Methods() {
						if m.Name() == "ChargeAlloc" {
							allocChargerMethod = m.Origin()
						}
					}
				}
			}
			break
		}
	}

	isPollerIface := func(typ types.Type) bool {
		if typ == nil || pollerIfaceObj == nil {
			return false
		}
		named, ok := types.Unalias(typ).(*types.Named)
		return ok && named.Obj() == pollerIfaceObj
	}

	isModeIface := func(typ types.Type) bool {
		if typ == nil || modeIfaceObj == nil {
			return false
		}
		named, ok := types.Unalias(typ).(*types.Named)
		return ok && named.Obj() == modeIfaceObj
	}

	isPollerOrModeParam := func(typ types.Type) bool {
		if isPollerIface(typ) || isModeIface(typ) {
			return true
		}
		if tp, ok := types.Unalias(typ).(*types.TypeParam); ok {
			return isModeIface(tp.Constraint())
		}
		return false
	}

	isConcretePollerType := func(typ types.Type) bool {
		if typ == nil {
			return false
		}
		named := namedType(typ)
		if named == nil {
			return false
		}
		if named.Obj() == pollerIfaceObj || named.Obj() == modeIfaceObj || named.Obj() == noopTypeObj {
			return false
		}
		if named.Obj() == activeTypeObj {
			return true
		}
		if named.Obj().Pkg() == nil {
			return false
		}
		pkgPath := named.Obj().Pkg().Path()
		name := named.Obj().Name()
		if pkgPath == storagePath && (name == "Poller" || name == "RealmPart" || name == "Space") {
			return true
		}
		if pkgPath == enginePath && (name == "agent" || name == "ExecutionContext" || name == "realm") {
			return true
		}
		if pkgPath == quietPath && name == "Context" {
			return true
		}
		return false
	}

	// Build forbidden direct function/method table.
	forbidden := map[*types.Func]string{}
	addEngineForbidden := func(name string) {
		for _, f := range prog.named(name) {
			forbidden[f.obj.Origin()] = name
		}
	}
	for _, name := range []string{
		"Poller.Poll",
		"PollerPollAtIndex",
		"agent.Poll",
		"agent.PollAt",
		"agent.PollStep",
	} {
		addEngineForbidden(name)
	}
	if cfg.forbidDebtAccounting {
		for _, name := range []string{
			"Poller.ChargeAlloc",
			"Poller.ChargeWork",
			"PollerFinishPollAt",
			"PollerRaise",
			"agent.ChargeAlloc",
			"agent.ChargeWork",
			"agent.FinishPollAt",
		} {
			addEngineForbidden(name)
		}
	}

	// Allowed debt-accounting functions when forbidDebtAccounting is false.
	allowedDebtAccounting := map[*types.Func]bool{}
	if !cfg.forbidDebtAccounting {
		for _, name := range []string{
			"Poller.ChargeAlloc",
			"Poller.ChargeWork",
			"PollerFinishPollAt",
			"agent.ChargeAlloc",
			"agent.ChargeWork",
			"agent.FinishPollAt",
		} {
			for _, f := range prog.named(name) {
				allowedDebtAccounting[f.obj.Origin()] = true
			}
		}
	}

	// Polling helpers that take a poll.Poller or poll.Mode argument and are non-polling when
	// that argument is poll.Bounded / nil / poll.Noop.
	pollerArgForbidden := map[*types.Func]string{}
	lookupPkgFunc := func(pkgPath, name string) *types.Func {
		for i := range prog.pkgs {
			if prog.pkgs[i].path == pkgPath {
				if fn, ok := prog.pkgs[i].pkg.Scope().Lookup(name).(*types.Func); ok {
					return fn.Origin()
				}
			}
		}
		return nil
	}
	lookupPkgMethod := func(pkgPath, typeName, methodName string) *types.Func {
		for i := range prog.pkgs {
			if prog.pkgs[i].path == pkgPath {
				if tn, ok := prog.pkgs[i].pkg.Scope().Lookup(typeName).(*types.TypeName); ok {
					if obj, _, _ := types.LookupFieldOrMethod(tn.Type(), true, prog.pkgs[i].pkg, methodName); obj != nil {
						if fn, ok := obj.(*types.Func); ok {
							return fn.Origin()
						}
					}
				}
			}
		}
		return nil
	}

	if pollPkg != nil {
		for _, name := range []string{
			"Step",
			"Steps",
			"Ranges",
			"SortFunc",
			"BeforeAllocBytes",
			"BeforeAllocFor",
			"MakeSlice",
			"MakeSliceCap",
			"MakeMap",
			"Append",
			"AppendCap",
			"AppendSlice",
			"ShrinkSlice",
			"ShrinkMap",
			"Copy",
			"CopyTo",
			"Clear",
		} {
			if fn := lookupPkgFunc(modulePath+"/internal/poll", name); fn != nil {
				pollerArgForbidden[fn] = "poll." + name
			}
		}
		for _, m := range []string{"Step", "Steps"} {
			if fn := lookupPkgMethod(modulePath+"/internal/poll", "Pacer", m); fn != nil {
				pollerArgForbidden[fn] = "(*poll.Pacer)." + m
			}
		}
		if cfg.forbidDebtAccounting {
			for _, name := range []string{"Work", "Flush"} {
				if fn := lookupPkgFunc(modulePath+"/internal/poll", name); fn != nil {
					pollerArgForbidden[fn] = "poll." + name
				}
			}
			if fn := lookupPkgMethod(modulePath+"/internal/poll", "Pacer", "Flush"); fn != nil {
				pollerArgForbidden[fn] = "(*poll.Pacer).Flush"
			}
			if fn := lookupPkgMethod(modulePath+"/internal/poll", "Active", "Poll"); fn != nil {
				forbidden[fn] = "poll.Active.Poll"
			}
			if fn := lookupPkgMethod(modulePath+"/internal/poll", "Active", "ChargeAlloc"); fn != nil {
				forbidden[fn] = "poll.Active.ChargeAlloc"
			}
		}
	}
	if fn := lookupPkgFunc(modulePath+"/internal/wtf8", "Chunks"); fn != nil {
		pollerArgForbidden[fn] = "wtf8.Chunks"
	}
	if fn := lookupPkgMethod(modulePath+"/internal/runtime/collection", "Table", "Next"); fn != nil {
		pollerArgForbidden[fn] = "(*collection.Table).Next"
	}

	usedGuarded := map[string]bool{}
	callerHasAllocLimit := map[*types.Func]bool{}
	hasAllocLimit := func(d *contractFuncDecl) bool {
		if allocLimitFuncObj == nil {
			return false
		}
		f := d.pkg.info.Defs[d.fn.Name].(*types.Func).Origin()
		if v, ok := callerHasAllocLimit[f]; ok {
			return v
		}
		var found bool
		ast.Inspect(d.fn.Body, func(n ast.Node) bool {
			if found {
				return false
			}
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			if fn, ok := used(d.pkg.info.Uses[id]).(*types.Func); ok && fn == allocLimitFuncObj {
				found = true
				return false
			}
			return true
		})
		callerHasAllocLimit[f] = found
		return found
	}

	type edge struct {
		next      contractNodeKey
		forbidden string
	}
	edgesCache := map[contractNodeKey][]edge{}

	var computeEdges func(key contractNodeKey) []edge
	computeEdges = func(key contractNodeKey) []edge {
		if cached, ok := edgesCache[key]; ok {
			return cached
		}
		d := decls[key.fn]
		if d == nil {
			edgesCache[key] = nil
			return nil
		}
		p := d.pkg
		sig := key.fn.Signature()

		noopParams := map[*types.TypeParam]bool{}
		if tparams := sig.TypeParams(); tparams != nil {
			for idx := range min(tparams.Len(), 64) {
				if key.noopMask&(1<<uint(idx)) != 0 {
					noopParams[tparams.At(idx)] = true
				}
			}
		}
		boundedVars := map[*types.Var]bool{}
		if params := sig.Params(); params != nil {
			for idx := range min(params.Len(), 64) {
				if key.boundedParams&(1<<uint(idx)) != 0 {
					boundedVars[params.At(idx).Origin()] = true
				}
			}
		}

		isNoopType := func(typ types.Type) bool {
			if typ == nil {
				return false
			}
			typ = types.Unalias(typ)
			if named, ok := typ.(*types.Named); ok {
				return noopTypeObj != nil && named.Obj() == noopTypeObj
			}
			if tp, ok := typ.(*types.TypeParam); ok {
				return noopParams[tp]
			}
			return false
		}

		var isBoundedExpr func(expr ast.Expr) bool
		isBoundedExpr = func(expr ast.Expr) bool {
			if expr == nil {
				return false
			}
			expr = ast.Unparen(expr)
			tv := p.info.Types[expr]
			if tv.IsNil() {
				return true
			}
			if isNoopType(tv.Type) {
				return true
			}
			if lit, ok := expr.(*ast.CompositeLit); ok && activeTypeObj != nil {
				if named := namedType(tv.Type); named != nil && named.Obj() == activeTypeObj {
					if len(lit.Elts) == 0 {
						return true
					}
					if len(lit.Elts) == 1 {
						if kv, ok := lit.Elts[0].(*ast.KeyValueExpr); ok {
							return isBoundedExpr(kv.Value)
						}
						return isBoundedExpr(lit.Elts[0])
					}
				}
			}
			if id := contractCalleeIdent(expr); id != nil {
				if v, ok := used(p.info.Uses[id]).(*types.Var); ok {
					if v == boundedVarObj || boundedVars[v] {
						return true
					}
				}
			}
			if key.boundedPoller && isPollerIface(tv.Type) {
				return true
			}
			return false
		}

		var evalCond func(expr ast.Expr) triState
		evalCond = func(expr ast.Expr) triState {
			switch e := ast.Unparen(expr).(type) {
			case *ast.CallExpr:
				if enabledFuncObj != nil {
					if id := contractCalleeIdent(e.Fun); id != nil {
						if target, ok := used(p.info.Uses[id]).(*types.Func); ok && target == enabledFuncObj {
							if inst, ok := p.info.Instances[id]; ok && inst.TypeArgs != nil && inst.TypeArgs.Len() == 1 {
								if isNoopType(inst.TypeArgs.At(0)) {
									return triFalse
								}
							}
						}
					}
				}
			case *ast.UnaryExpr:
				if e.Op == token.NOT {
					switch evalCond(e.X) {
					case triTrue:
						return triFalse
					case triFalse:
						return triTrue
					}
				}
			case *ast.BinaryExpr:
				switch e.Op {
				case token.LAND:
					l := evalCond(e.X)
					if l == triFalse {
						return triFalse
					}
					r := evalCond(e.Y)
					if r == triFalse {
						return triFalse
					}
					if l == triTrue && r == triTrue {
						return triTrue
					}
				case token.LOR:
					l := evalCond(e.X)
					if l == triTrue {
						return triTrue
					}
					r := evalCond(e.Y)
					if r == triTrue {
						return triTrue
					}
					if l == triFalse && r == triFalse {
						return triFalse
					}
				}
			}
			return triUnknown
		}

		var out []edge
		seenNext := map[contractNodeKey]bool{}
		seenForbidden := map[string]bool{}
		addNext := func(next contractNodeKey) {
			if !seenNext[next] {
				seenNext[next] = true
				out = append(out, edge{next: next})
			}
		}
		addForbidden := func(name string) {
			if !seenForbidden[name] {
				seenForbidden[name] = true
				out = append(out, edge{forbidden: name})
			}
		}

		// hasActivePollerArg reports whether call passes any non-bounded Poller/Mode argument.
		hasActivePollerArg := func(call *ast.CallExpr, calleeSig *types.Signature, calleeNoopMask uint64) bool {
			params := calleeSig.Params()
			foundPollerParam := false
			for idx := range min(len(call.Args), params.Len()) {
				pt := params.At(idx).Type()
				if !isPollerOrModeParam(pt) {
					continue
				}
				foundPollerParam = true
				if tp, ok := types.Unalias(pt).(*types.TypeParam); ok {
					if calleeNoopMask&(1<<uint(tp.Index())) != 0 {
						continue
					}
				}
				if !isBoundedExpr(call.Args[idx]) {
					return true
				}
			}
			return !foundPollerParam
		}

		var walk func(node ast.Node)
		walk = func(node ast.Node) {
			ast.Inspect(node, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.BlockStmt:
					for idx, stmt := range n.List {
						walk(stmt)
						ifStmt, ok := stmt.(*ast.IfStmt)
						if !ok {
							continue
						}
						var terminated bool
						switch evalCond(ifStmt.Cond) {
						case triTrue:
							terminated = contractBlockAlwaysReturns(ifStmt.Body)
						case triFalse:
							if elseBlock, ok := ifStmt.Else.(*ast.BlockStmt); ok {
								terminated = contractBlockAlwaysReturns(elseBlock)
							}
						}
						if terminated {
							hasLabel := false
							for _, rest := range n.List[idx+1:] {
								if _, ok := rest.(*ast.LabeledStmt); ok {
									hasLabel = true
									break
								}
							}
							if !hasLabel {
								break
							}
						}
					}
					return false
				case *ast.IfStmt:
					if n.Init != nil {
						walk(n.Init)
					}
					walk(n.Cond)
					switch evalCond(n.Cond) {
					case triFalse:
						if n.Else != nil {
							walk(n.Else)
						}
					case triTrue:
						walk(n.Body)
					default:
						walk(n.Body)
						if n.Else != nil {
							walk(n.Else)
						}
					}
					return false
				case *ast.ForStmt:
					if n.Init != nil {
						walk(n.Init)
					}
					if n.Cond != nil {
						walk(n.Cond)
						if evalCond(n.Cond) == triFalse {
							return false
						}
					}
					if n.Post != nil {
						walk(n.Post)
					}
					walk(n.Body)
					return false
				case *ast.BinaryExpr:
					if n.Op == token.LAND && evalCond(n.X) == triFalse {
						walk(n.X)
						return false
					}
					if n.Op == token.LOR && evalCond(n.X) == triTrue {
						walk(n.X)
						return false
					}
				case *ast.CallExpr:
					// Inspect receiver and arguments first, then handle the call target directly.
					for _, arg := range n.Args {
						walk(arg)
					}
					if sel, ok := ast.Unparen(n.Fun).(*ast.SelectorExpr); ok {
						walk(sel.X)
					}
					id := contractCalleeIdent(n.Fun)
					if id == nil {
						return false
					}
					callee, ok := used(p.info.Uses[id]).(*types.Func)
					if !ok {
						return false
					}

					// Check audited guarded edge (e.g. ArraySliceKernel0/2 -> CopyElementRange).
					if len(cfg.guardedEdges) > 0 {
						edgeName := key.fn.FullName() + " -> " + callee.FullName()
						if reason, guarded := cfg.guardedEdges[edgeName]; guarded {
							if !strings.Contains(reason, "poll.AllocLimit") || hasAllocLimit(d) {
								usedGuarded[edgeName] = true
								return false
							}
						}
					}

					// Bounded sub-interval debt accounting is allowed for PaceShort kernels.
					if allowedDebtAccounting[callee] {
						return false
					}

					// Check interface calls on poll.Poller / poll.Mode / poll.AllocCharger.
					if callee == pollerPollMethod || callee == modePollMethod || (cfg.forbidDebtAccounting && callee == allocChargerMethod) {
						if sel, ok := ast.Unparen(n.Fun).(*ast.SelectorExpr); ok && isBoundedExpr(sel.X) {
							return false
						}
						addForbidden(callee.FullName())
						return false
					}

					// Compute generic poll.Noop type argument mask.
					var targetNoopMask uint64
					if inst, ok := p.info.Instances[id]; ok && inst.TypeArgs != nil {
						for idx := range min(inst.TypeArgs.Len(), 64) {
							if isNoopType(inst.TypeArgs.At(idx)) {
								targetNoopMask |= 1 << uint(idx)
							}
						}
					}

					// Check direct forbidden primitives.
					if name := forbidden[callee]; name != "" {
						addForbidden(name)
						return false
					}

					// Check poller-argument forbidden primitives (poll.*, Pacer.Step, wtf8.Chunks, Table.Next).
					if name := pollerArgForbidden[callee]; name != "" {
						if hasActivePollerArg(n, callee.Signature(), targetNoopMask) {
							addForbidden(name)
						}
						return false
					}

					// Follow declared module functions.
					if decls[callee] != nil {
						calleeSig := callee.Signature()
						params := calleeSig.Params()
						var targetBoundedParams uint64
						var hasUnboundedPollerParam bool
						var hasConcretePollerArg bool
						for idx := range min(len(n.Args), params.Len()) {
							pt := params.At(idx).Type()
							if isConcretePollerType(pt) {
								hasConcretePollerArg = true
							}
							if !isPollerOrModeParam(pt) {
								continue
							}
							if idx < 64 && isBoundedExpr(n.Args[idx]) {
								targetBoundedParams |= 1 << uint(idx)
							} else {
								hasUnboundedPollerParam = true
							}
						}
						if recv := calleeSig.Recv(); recv != nil && isConcretePollerType(recv.Type()) {
							hasConcretePollerArg = true
						}
						targetBoundedPoller := (targetBoundedParams != 0 && !hasUnboundedPollerParam && !hasConcretePollerArg) ||
							(key.boundedPoller && !hasUnboundedPollerParam && !hasConcretePollerArg)
						addNext(contractNodeKey{
							fn:            callee,
							noopMask:      targetNoopMask,
							boundedParams: targetBoundedParams,
							boundedPoller: targetBoundedPoller,
						})
					}
					return false
				case *ast.Ident:
					// Function value reference (e.g. callback passed to another function).
					if target, ok := used(p.info.Uses[n]).(*types.Func); ok && target != key.fn {
						var targetNoopMask uint64
						if inst, ok := p.info.Instances[n]; ok && inst.TypeArgs != nil {
							for idx := range min(inst.TypeArgs.Len(), 64) {
								if isNoopType(inst.TypeArgs.At(idx)) {
									targetNoopMask |= 1 << uint(idx)
								}
							}
						}
						if name := forbidden[target]; name != "" {
							addForbidden(name)
						} else if decls[target] != nil {
							addNext(contractNodeKey{
								fn:       target,
								noopMask: targetNoopMask,
							})
						}
					}
				}
				return true
			})
		}

		walk(d.fn.Body)
		edgesCache[key] = out
		return out
	}

	slices.SortFunc(roots, func(a, b *types.Func) int {
		return strings.Compare(a.FullName(), b.FullName())
	})
	roots = slices.Compact(roots)

	var violations []noPollViolation
	for _, root := range roots {
		rootKey := contractNodeKey{fn: root}
		parent := map[contractNodeKey]contractNodeKey{rootKey: {}}
		queue := []contractNodeKey{rootKey}
		var hitKey contractNodeKey
		var hitForbidden string
		for len(queue) > 0 && hitForbidden == "" {
			cur := queue[0]
			queue = queue[1:]
			for _, e := range computeEdges(cur) {
				if e.forbidden != "" {
					hitKey = cur
					hitForbidden = e.forbidden
					break
				}
				if _, seen := parent[e.next]; seen {
					continue
				}
				parent[e.next] = cur
				queue = append(queue, e.next)
			}
		}
		if hitForbidden != "" {
			var chain []string
			for cur := hitKey; cur.fn != nil; cur = parent[cur] {
				chain = append(chain, cur.fn.FullName())
			}
			slices.Reverse(chain)
			chain = append(chain, hitForbidden)
			violations = append(violations, noPollViolation{
				root:      root.FullName(),
				forbidden: hitForbidden,
				chain:     chain,
			})
		}
	}

	for edgeName := range cfg.guardedEdges {
		if !usedGuarded[edgeName] {
			t.Errorf("stale shortKernelGuardedEdges entry: %s", edgeName)
		}
	}

	return violations
}

// discoverShortKernelRoots finds every kernel or iterator step function wired into
// engine.RegisterNativeWithKernels or engine.RegisterPlainIteratorNext with PaceShort.
func discoverShortKernelRoots(t *testing.T, prog *program) []*types.Func {
	t.Helper()

	var (
		registerWithKernels *types.Func
		registerPlainIter   *types.Func
		paceShortConst      *types.Const
	)
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if p.path != enginePath {
			continue
		}
		if fn, ok := p.pkg.Scope().Lookup("RegisterNativeWithKernels").(*types.Func); ok {
			registerWithKernels = fn.Origin()
		}
		if fn, ok := p.pkg.Scope().Lookup("RegisterPlainIteratorNext").(*types.Func); ok {
			registerPlainIter = fn.Origin()
		}
		if c, ok := p.pkg.Scope().Lookup("PaceShort").(*types.Const); ok {
			paceShortConst = c
		}
		break
	}
	if registerWithKernels == nil || registerPlainIter == nil || paceShortConst == nil {
		t.Fatalf("missing engine registration symbols (RegisterNativeWithKernels=%v, RegisterPlainIteratorNext=%v, PaceShort=%v)",
			registerWithKernels, registerPlainIter, paceShortConst)
	}

	// Collect package-level var initializers to resolve Contract: shortContract.
	varInit := map[*types.Var]struct {
		pkg  *checkedPackage
		expr ast.Expr
	}{}
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		for _, file := range p.files {
			for _, decl := range file.Decls {
				gd, ok := decl.(*ast.GenDecl)
				if !ok || gd.Tok != token.VAR {
					continue
				}
				for _, spec := range gd.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok || len(vs.Names) != len(vs.Values) {
						continue
					}
					for idx, name := range vs.Names {
						if v, ok := p.info.Defs[name].(*types.Var); ok {
							varInit[v.Origin()] = struct {
								pkg  *checkedPackage
								expr ast.Expr
							}{
								pkg:  p,
								expr: vs.Values[idx],
							}
						}
					}
				}
			}
		}
	}

	isPaceShortExpr := func(p *checkedPackage, expr ast.Expr) bool {
		if id := contractCalleeIdent(expr); id != nil {
			if c, ok := p.info.Uses[id].(*types.Const); ok {
				return c == paceShortConst
			}
		}
		return false
	}

	var contractIsPaceShort func(p *checkedPackage, expr ast.Expr) bool
	contractIsPaceShort = func(p *checkedPackage, expr ast.Expr) bool {
		switch e := ast.Unparen(expr).(type) {
		case *ast.CompositeLit:
			for _, elt := range e.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Pace" {
					return isPaceShortExpr(p, kv.Value)
				}
			}
		case *ast.Ident:
			if v, ok := used(p.info.Uses[e]).(*types.Var); ok {
				if init, ok := varInit[v]; ok {
					return contractIsPaceShort(init.pkg, init.expr)
				}
			}
		case *ast.SelectorExpr:
			if v, ok := used(p.info.Uses[e.Sel]).(*types.Var); ok {
				if init, ok := varInit[v]; ok {
					return contractIsPaceShort(init.pkg, init.expr)
				}
			}
		}
		return false
	}

	var roots []*types.Func
	addFuncExpr := func(p *checkedPackage, expr ast.Expr) {
		if id := contractCalleeIdent(expr); id != nil {
			if fn, ok := used(p.info.Uses[id]).(*types.Func); ok {
				roots = append(roots, fn)
			}
		}
	}

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		for _, file := range p.files {
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				id := contractCalleeIdent(call.Fun)
				if id == nil {
					return true
				}
				callee, ok := used(p.info.Uses[id]).(*types.Func)
				if !ok {
					return true
				}
				switch callee {
				case registerWithKernels:
					if len(call.Args) != 2 {
						return true
					}
					lit, ok := ast.Unparen(call.Args[1]).(*ast.CompositeLit)
					if !ok {
						return true
					}
					var isShort bool
					var kernelExprs []ast.Expr
					for _, elt := range lit.Elts {
						kv, ok := elt.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						key, ok := kv.Key.(*ast.Ident)
						if !ok {
							continue
						}
						switch key.Name {
						case "Contract":
							isShort = contractIsPaceShort(p, kv.Value)
						case "Number1", "Number2", "Method0", "Method1", "Method2":
							kernelExprs = append(kernelExprs, kv.Value)
						}
					}
					if isShort {
						for _, expr := range kernelExprs {
							addFuncExpr(p, expr)
						}
					}
				case registerPlainIter:
					if len(call.Args) != 5 {
						return true
					}
					if isPaceShortExpr(p, call.Args[1]) {
						addFuncExpr(p, call.Args[3])
						addFuncExpr(p, call.Args[4])
					}
				}
				return true
			})
		}
	}

	return roots
}

// TestShortKernelContractNoPoll verifies that every native kernel and plain iterator step
// declared with engine.PaceShort cannot transitively reach unbounded or allocation-polling
// primitives without a poll.Bounded or poll.Noop guard.
func TestShortKernelContractNoPoll(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		roots := discoverShortKernelRoots(t, prog)
		if len(roots) == 0 {
			t.Fatal("discovered no PaceShort kernels or iterator steps")
		}
		cfg := noPollConfig{
			forbidDebtAccounting: false,
			guardedEdges:         shortKernelGuardedEdges,
		}
		for _, v := range analyzeNoPollRoots(t, prog, roots, cfg) {
			t.Errorf("PaceShort kernel %s reaches forbidden %s: %s", v.root, v.forbidden, strings.Join(v.chain, " > "))
		}
	})
}

var (
	validateProgramOnce sync.Once
	validateProgramVal  *program
	validateProgramErr  error
)

func loadValidateProgram(goTool string, bt buildTarget) (*program, error) {
	listCmd := exec.Command(goTool, "list", "-tags=ekumavalidate", "../../...")
	listCmd.Env = targetEnv(bt)
	var listStderr bytes.Buffer
	listCmd.Stderr = &listStderr
	listOut, err := listCmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(listStderr.String()); msg != "" {
			return nil, fmt.Errorf("go list -tags=ekumavalidate (%s): %w: %s", bt, err, msg)
		}
		return nil, fmt.Errorf("go list -tags=ekumavalidate (%s): %w", bt, err)
	}
	var targetPkgs []string
	for pkg := range strings.SplitSeq(strings.TrimSpace(string(listOut)), "\n") {
		if pkg == "" || isTestOnlyPackage(pkg) {
			continue
		}
		targetPkgs = append(targetPkgs, pkg)
	}

	args := append([]string{"list", "-deps", "-export", "-tags=ekumavalidate", "-json=Dir,ImportPath,GoFiles,Export,DepOnly,Deps"}, targetPkgs...)
	cmd := exec.Command(goTool, args...)
	cmd.Env = targetEnv(bt)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("go list -tags=ekumavalidate (%s): %w: %s", bt, err, msg)
		}
		return nil, fmt.Errorf("go list -tags=ekumavalidate (%s): %w", bt, err)
	}

	type sourcePackage struct {
		Dir, ImportPath, Export string
		GoFiles, Deps           []string
		DepOnly                 bool
	}
	exports := map[string]string{}
	fset := token.NewFileSet()
	imp := &sourceImporter{
		checked: map[string]*types.Package{},
		exports: importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
			return os.Open(exports[path])
		}),
	}
	config := types.Config{
		Importer: imp,
		Sizes:    types.SizesFor("gc", bt.goarch),
	}
	prog := program{
		deps:   make(map[string][]string),
		goos:   bt.goos,
		goarch: bt.goarch,
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var sp sourcePackage
		if err := dec.Decode(&sp); err != nil {
			return nil, err
		}
		if isTestOnlyPackage(sp.ImportPath) {
			continue
		}
		exports[sp.ImportPath] = sp.Export
		if sp.DepOnly && !slices.ContainsFunc(sp.Deps, func(path string) bool {
			return imp.checked[path] != nil
		}) {
			continue
		}
		p := checkedPackage{
			path: sp.ImportPath,
			fset: fset,
			info: types.Info{
				Types:      map[ast.Expr]types.TypeAndValue{},
				Defs:       map[*ast.Ident]types.Object{},
				Uses:       map[*ast.Ident]types.Object{},
				Selections: map[*ast.SelectorExpr]*types.Selection{},
				Instances:  map[*ast.Ident]types.Instance{},
			},
		}
		for _, name := range sp.GoFiles {
			file, err := parser.ParseFile(fset, filepath.Join(sp.Dir, name), nil, parser.ParseComments|parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			p.files = append(p.files, file)
		}
		p.pkg, err = config.Check(p.path, fset, p.files, &p.info)
		if err != nil {
			return nil, err
		}
		imp.checked[p.path] = p.pkg
		if !sp.DepOnly {
			prog.pkgs = append(prog.pkgs, p)
		}
	}
	for _, path := range enginePackages {
		i := slices.IndexFunc(prog.pkgs, func(p checkedPackage) bool {
			return p.path == path
		})
		if i < 0 {
			return nil, fmt.Errorf("no package %s", path)
		}
		prog.engine = append(prog.engine, prog.pkgs[i])
	}
	prog.indexFuncs()
	return &prog, nil
}

func checkValidateProgram(t *testing.T) *program {
	t.Helper()
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("Go toolchain unavailable")
	}
	validateProgramOnce.Do(func() {
		validateProgramVal, validateProgramErr = loadValidateProgram(goTool, activeTarget())
	})
	if validateProgramErr != nil {
		t.Fatal(validateProgramErr)
	}
	return validateProgramVal
}

func discoverValidateRoots(prog *program) []*types.Func {
	var roots []*types.Func
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		for _, file := range p.files {
			if !strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				if fobj, ok := p.info.Defs[fn.Name].(*types.Func); ok {
					roots = append(roots, fobj.Origin())
				}
			}
		}
	}
	return roots
}

// TestValidateNoPoll verifies that no function declared in any *_validate.go file under
// -tags=ekumavalidate can transitively invoke polling or poller debt-accounting primitives.
func TestValidateNoPoll(t *testing.T) {
	t.Parallel()
	prog := checkValidateProgram(t)
	roots := discoverValidateRoots(prog)
	if len(roots) == 0 {
		t.Fatal("discovered no functions in *_validate.go files")
	}
	cfg := noPollConfig{
		forbidDebtAccounting: true,
		guardedEdges:         validateKnownPolledEdges,
	}
	for _, v := range analyzeNoPollRoots(t, prog, roots, cfg) {
		t.Errorf("validate function %s reaches forbidden %s: %s", v.root, v.forbidden, strings.Join(v.chain, " > "))
	}
}

type syntheticSrcFile struct {
	pkgPath  string
	filename string
	src      string
}

func buildSyntheticProgram(t *testing.T, files []syntheticSrcFile) *program {
	t.Helper()
	fset := token.NewFileSet()
	imp := mapImporter{}
	pkgFiles := map[string][]syntheticSrcFile{}
	var pkgOrder []string
	for _, sf := range files {
		if _, seen := pkgFiles[sf.pkgPath]; !seen {
			pkgOrder = append(pkgOrder, sf.pkgPath)
		}
		pkgFiles[sf.pkgPath] = append(pkgFiles[sf.pkgPath], sf)
	}

	var prog program
	for _, pkgPath := range pkgOrder {
		var parsed []*ast.File
		for _, sf := range pkgFiles[pkgPath] {
			file, err := parser.ParseFile(fset, sf.filename, sf.src, parser.ParseComments|parser.SkipObjectResolution)
			if err != nil {
				t.Fatalf("parse %s: %v", sf.filename, err)
			}
			parsed = append(parsed, file)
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
		pkg, err := cfg.Check(pkgPath, fset, parsed, &info)
		if err != nil {
			t.Fatalf("type-check %s: %v", pkgPath, err)
		}
		imp[pkgPath] = pkg
		cp := checkedPackage{
			path:  pkgPath,
			pkg:   pkg,
			fset:  fset,
			files: parsed,
			info:  info,
		}
		prog.pkgs = append(prog.pkgs, cp)
	}
	for _, path := range enginePackages {
		if i := slices.IndexFunc(prog.pkgs, func(p checkedPackage) bool { return p.path == path }); i >= 0 {
			prog.engine = append(prog.engine, prog.pkgs[i])
		}
	}
	prog.indexFuncs()
	return &prog
}

const syntheticPollSrc = `package poll
type Poller interface { Poll() }
type Mode interface { Poll(); isPollMode() }
type AllocCharger interface { ChargeAlloc(bytes int) }
type Token struct{}
func (Token) isPollMode() {}
type Noop struct{}
func (Noop) Poll() {}
func (Noop) isPollMode() {}
var Bounded Poller = Noop{}
type Active struct { Poller Poller }
func (a Active) Poll() { if a.Poller != nil { a.Poller.Poll() } }
func (a Active) ChargeAlloc(bytes int) {}
func (Active) isPollMode() {}
func Enabled[P Mode]() bool {
	var zero P
	_, noop := any(zero).(Noop)
	return !noop
}
func AllocLimit[T any]() int { return 4096 }
type Pacer struct { steps int }
func (p *Pacer) Step(poller Poller) { if poller != nil { poller.Poll() } }
func (p *Pacer) Flush(poller Poller) { if poller != nil { poller.Poll() } }
func Step[P Mode](pacer *Pacer, p P) { p.Poll() }
func MakeSlice[T any](p Poller, n int) []T { if p != nil { p.Poll() }; return make([]T, n) }
`

const syntheticHeapSrc = `package heap
import "github.com/hajimehoshi/ekuma/internal/poll"
type Poller struct { poll.Token }
func (p *Poller) Poll() {}
func (p *Poller) ChargeAlloc(bytes int) {}
type RealmPart struct { Poller Poller }
type Value struct{}
type Object struct{}
type Native struct{}
func GenericHelper[P poll.Mode](p P) {
	if !poll.Enabled[P]() {
		return
	}
	p.Poll()
}
func PolledKeys(p poll.Poller) []string {
	var pacer poll.Pacer
	pacer.Step(p)
	return nil
}
`

func TestShortKernelContractNoPollUnit(t *testing.T) {
	t.Parallel()
	prog := buildSyntheticProgram(t, []syntheticSrcFile{
		{
			pkgPath:  modulePath + "/internal/poll",
			filename: "poll.go",
			src:      syntheticPollSrc,
		},
		{
			pkgPath:  storagePath,
			filename: "heap.go",
			src:      syntheticHeapSrc,
		},
		{
			pkgPath:  modulePath + "/internal/datetime",
			filename: "parse.go",
			src: `package datetime
import "github.com/hajimehoshi/ekuma/internal/poll"
type scanner struct {
	poll  poll.Poller
	pacer poll.Pacer
}
func (s *scanner) step() {
	s.pacer.Step(s.poll)
}
func Parse(p poll.Poller) {
	sc := scanner{poll: p}
	sc.step()
}
`,
		},
		{
			pkgPath:  quietPath,
			filename: "quiet.go",
			src: `package quiet
import (
	"github.com/hajimehoshi/ekuma/internal/datetime"
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
)
type Context struct { realm *heap.RealmPart }
func GoodChargeKernel(q Context) {
	q.realm.Poller.ChargeAlloc(16)
}
func GoodBoundedKernel(q Context) {
	datetime.Parse(poll.Bounded)
}
func GoodNoopKernel(q Context) {
	heap.GenericHelper(poll.Noop{})
}
func BadPollKernel(q Context) {
	q.realm.Poller.Poll()
}
func BadAllocKernel(q Context) {
	_ = poll.MakeSlice[heap.Value](&q.realm.Poller, 100)
}
func PolledOKKernel(q Context) {
	q.realm.Poller.Poll()
}
func BadShortIterStep(q Context, o *heap.Object, s any) (heap.Value, bool) {
	_ = heap.PolledKeys(&q.realm.Poller)
	return heap.Value{}, false
}
func GoodShortIterStep(q Context, o *heap.Object, s any) (heap.Value, bool) {
	return heap.Value{}, true
}
`,
		},
		{
			pkgPath:  enginePath,
			filename: "engine.go",
			src: `package engine
import (
	"github.com/hajimehoshi/ekuma/internal/runtime/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/runtime/quiet"
)
type shortcutPace uint8
const (
	PaceShort shortcutPace = 1
	PacePolled shortcutPace = 2
)
type ShortcutContract struct { Pace shortcutPace }
type Kernels struct {
	Method0 func(quiet.Context)
	Contract ShortcutContract
}
func RegisterNativeWithKernels(f func(), k Kernels) heap.Native { return heap.Native{} }
func RegisterPlainIteratorNext[T any](realm int, pace shortcutPace, msg string, step func(quiet.Context, *heap.Object, T) (heap.Value, bool), pair any) heap.Native {
	return heap.Native{}
}
`,
		},
		{
			pkgPath:  modulePath + "/internal/builtin",
			filename: "builtin.go",
			src: `package builtin
import (
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
	"github.com/hajimehoshi/ekuma/internal/runtime/quiet"
)
var shortContract = engine.ShortcutContract{Pace: engine.PaceShort}
var polledContract = engine.ShortcutContract{Pace: engine.PacePolled}
var (
	_ = engine.RegisterNativeWithKernels(nil, engine.Kernels{Method0: quiet.GoodChargeKernel, Contract: shortContract})
	_ = engine.RegisterNativeWithKernels(nil, engine.Kernels{Method0: quiet.GoodBoundedKernel, Contract: shortContract})
	_ = engine.RegisterNativeWithKernels(nil, engine.Kernels{Method0: quiet.GoodNoopKernel, Contract: shortContract})
	_ = engine.RegisterNativeWithKernels(nil, engine.Kernels{Method0: quiet.BadPollKernel, Contract: shortContract})
	_ = engine.RegisterNativeWithKernels(nil, engine.Kernels{Method0: quiet.BadAllocKernel, Contract: shortContract})
	_ = engine.RegisterNativeWithKernels(nil, engine.Kernels{Method0: quiet.PolledOKKernel, Contract: polledContract})
	_ = engine.RegisterPlainIteratorNext(0, engine.PaceShort, "", quiet.BadShortIterStep, nil)
	_ = engine.RegisterPlainIteratorNext(0, engine.PaceShort, "", quiet.GoodShortIterStep, nil)
)
`,
		},
	})

	roots := discoverShortKernelRoots(t, prog)
	violations := analyzeNoPollRoots(t, prog, roots, noPollConfig{
		forbidDebtAccounting: false,
	})
	var gotRoots []string
	for _, v := range violations {
		gotRoots = append(gotRoots, v.root)
	}
	wantRoots := []string{
		quietPath + ".BadAllocKernel",
		quietPath + ".BadPollKernel",
		quietPath + ".BadShortIterStep",
	}
	if !slices.Equal(gotRoots, wantRoots) {
		t.Errorf("violations = %v, want %v", gotRoots, wantRoots)
	}
}

func TestValidateNoPollUnit(t *testing.T) {
	t.Parallel()
	prog := buildSyntheticProgram(t, []syntheticSrcFile{
		{
			pkgPath:  modulePath + "/internal/poll",
			filename: "poll.go",
			src:      syntheticPollSrc,
		},
		{
			pkgPath:  storagePath,
			filename: "heap.go",
			src:      syntheticHeapSrc,
		},
		{
			pkgPath:  storagePath,
			filename: "check_validate.go",
			src: `package heap
import "github.com/hajimehoshi/ekuma/internal/poll"
func goodValidateNoop() {
	GenericHelper(poll.Noop{})
}
func goodValidateBounded() {
	_ = PolledKeys(poll.Bounded)
}
func badValidatePolledHelper(r *RealmPart) {
	_ = PolledKeys(&r.Poller)
}
func badValidateChargeAlloc(r *RealmPart) {
	r.Poller.ChargeAlloc(16)
}
`,
		},
	})

	roots := discoverValidateRoots(prog)
	violations := analyzeNoPollRoots(t, prog, roots, noPollConfig{
		forbidDebtAccounting: true,
	})
	var gotRoots []string
	for _, v := range violations {
		gotRoots = append(gotRoots, v.root)
	}
	wantRoots := []string{
		storagePath + ".badValidateChargeAlloc",
		storagePath + ".badValidatePolledHelper",
	}
	if !slices.Equal(gotRoots, wantRoots) {
		t.Errorf("violations = %v, want %v", gotRoots, wantRoots)
	}
}

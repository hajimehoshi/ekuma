// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package archtest_test

import (
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/value"
)

// nilPollAllowlist lists non-test terminal callers that intentionally pass nil to a poll func()
// parameter on provably bounded inputs, context-free public Go APIs, or test/conformance harnesses.
// Generic "unpolled convenience wrapper" entries are forbidden.
// nilPollAllowlist is loaded from testdata/nilpoll.tsv.

// packageLocalPollStepNames lists package-local polling helpers recognized by static
// polling checks. Every listed symbol must exist in the checked program.
var packageLocalPollStepNames = map[string]bool{
	"poll.Ranges":            true,
	"poll.ScanRanges":        true,
	"wtf8.Chunks":            true,
	"parser.parser.step":     true,
	"parser.parser.enter":    true,
	"compiler.compiler.step": true,
	"intl/number.callPoll":   true,
	"numconv.callPoll":       true,
	"regexp.compiler.step":   true,
	"regexp.parser.step":     true,
	"regexp.Matcher.poll":    true,
	"datetime.scanner.step":  true,
	"ekuma.stepValueOf":      true,
}

// TestNoNilPoll checks that non-test code does not pass literal nil or poll.Func(nil) to a
// poll.Poller parameter unless annotated with //ekuma:bounded-nilpoll, preventing uninterruptible
// loops on large inputs.
func TestNoNilPoll(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var pollerObj, pollFuncObj types.Object
		for _, p := range prog.pkgs {
			if p.path == modulePath+"/internal/poll" {
				pollerObj = p.pkg.Scope().Lookup("Poller")
				pollFuncObj = p.pkg.Scope().Lookup("Func")
				break
			}
		}
		if pollerObj == nil || pollFuncObj == nil {
			t.Fatal("poll.Poller or poll.Func not found")
		}
		isNilPollerExpr := func(p *checkedPackage, expr ast.Expr) bool {
			expr = ast.Unparen(expr)
			if p.info.Types[expr].IsNil() {
				return true
			}
			// Detect poll.Func(nil) typed-nil conversion.
			conv, ok := expr.(*ast.CallExpr)
			if !ok || len(conv.Args) != 1 || !p.info.Types[conv.Fun].IsType() {
				return false
			}
			named, ok := types.Unalias(p.info.TypeOf(conv.Fun)).(*types.Named)
			if !ok || named.Obj() != pollFuncObj {
				return false
			}
			return p.info.Types[ast.Unparen(conv.Args[0])].IsNil()
		}
		var dirs *directiveIndex
		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			if dirs == nil {
				dirs = newDirectiveIndex(p.fset)
			}
			for _, file := range p.files {
				dirs.addFile(file)
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil || isDebugOrValidateFunc(&p, file, fn) {
						continue
					}
					owner := shortOwner(&p, fn)
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						sig, ok := p.info.TypeOf(call.Fun).Underlying().(*types.Signature)
						if !ok || p.info.Types[call.Fun].IsType() {
							return true
						}
						for i := range min(sig.Params().Len(), len(call.Args)) {
							param := sig.Params().At(i)
							named, ok := types.Unalias(param.Type()).(*types.Named)
							if !ok || named.Obj() != pollerObj {
								continue
							}
							if isNilPollerExpr(&p, call.Args[i]) {
								if !dirs.consumeEnclosingStmt(file, dirBoundedNilPoll, fn.Body, call) {
									t.Errorf("%v: %s passes nil to poll.Poller parameter; use poll.Bounded or poll.Noop{}", p.fset.Position(call.Args[i].Pos()), owner)
								}
							}
						}
						return true
					})
				}
			}
		}
		if dirs != nil {
			dirs.reportErrors(t, dirBoundedNilPoll)
		}
	})
}

// unpolledChainWalkAllowlist lists non-test functions whose loops access BoundFunc.Target,
// ProxyState.Target, Shape.Proto, or ExecutionContext.ProtoOf without directly invoking a
// polling method inside the loop body.
var unpolledChainWalkAllowlist = map[string]string{
	"runtime/engine.diagnosticFunctionName":        "bounded to limit = 1000 bytes of prefix",
	"runtime/engine.agent.execFast":                "bytecode fast path yields to exec on backedge interrupts and bounds inline OpInstanceof walk to poll.Interval",
	"runtime/internal/heap.DiagnosticDataProperty": "diagnostic lookup cannot panic with InterruptSignal; bounded to maxDiagnosticProtoDepth",
}

// TestChainWalkPolling checks that loops traversing BoundFunc.Target, ProxyState.Target,
// Shape.Proto, or ExecutionContext.ProtoOf invoke a cancellation polling method unless
// explicitly allowlisted with a documented bound.
func TestChainWalkPolling(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		chainTargets := map[types.Object]string{
			prog.field(t, "Shape", "proto"): "Shape.proto",
		}
		for _, name := range []string{
			"BoundFunc.Target",
			"ProxyState.Target",
			"Shape.Proto",
			"ExecutionContext.ProtoOf",
		} {
			for _, obj := range prog.function(t, name) {
				chainTargets[used(obj)] = name
			}
		}

		pollFuncs := map[types.Object]bool{}
		for _, name := range []string{
			"agent.Poll",
			"Poller.Poll",
			"agent.PollAt",
			"agent.PollStep",
			"PollerPollAtIndex",
			"ExecutionContext.proxyEnter",
		} {
			for _, obj := range prog.function(t, name) {
				pollFuncs[used(obj)] = true
			}
		}
		for _, fn := range pollPacerMethods(t, prog) {
			pollFuncs[used(fn)] = true
		}

		usedAllow := map[string]bool{}
		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil || isDebugOrValidateFunc(&p, file, fn) {
						continue
					}
					owner := shortOwner(&p, fn)
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						var header []ast.Node
						var body *ast.BlockStmt
						switch loop := n.(type) {
						case *ast.ForStmt:
							header = []ast.Node{loop.Init, loop.Cond, loop.Post}
							body = loop.Body
						case *ast.RangeStmt:
							header = []ast.Node{loop.X}
							body = loop.Body
						default:
							return true
						}
						var walked string
						checkTarget := func(root ast.Node) {
							if root == nil || walked != "" {
								return
							}
							ast.Inspect(root, func(sub ast.Node) bool {
								if sub != root {
									switch sub.(type) {
									case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit:
										return false
									}
								}
								if id, ok := sub.(*ast.Ident); ok {
									if what := chainTargets[used(p.info.Uses[id])]; what != "" {
										walked = what
										return false
									}
								}
								return true
							})
						}
						for _, h := range header {
							checkTarget(h)
						}
						checkTarget(body)
						if walked == "" {
							return true
						}

						polled := false
						ast.Inspect(body, func(sub ast.Node) bool {
							if sub != body {
								switch sub.(type) {
								case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit:
									return false
								}
							}
							call, ok := sub.(*ast.CallExpr)
							if !ok {
								return true
							}
							var id *ast.Ident
							switch fun := ast.Unparen(call.Fun).(type) {
							case *ast.Ident:
								id = fun
							case *ast.SelectorExpr:
								id = fun.Sel
							}
							if id != nil && pollFuncs[used(p.info.Uses[id])] {
								polled = true
								return false
							}
							return true
						})
						if !polled {
							if unpolledChainWalkAllowlist[owner] != "" {
								usedAllow[owner] = true
							} else {
								t.Errorf("%v: %s loop accesses %s without polling", p.fset.Position(n.Pos()), owner, walked)
							}
						}
						return true
					})
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(unpolledChainWalkAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no unpolledChainWalkAllowlist entry", name)
			}
		}
	})
}

// recursivePollAllowlist lists non-test functions participating in recursive call cycles whose
// recursion depth is provably bounded without calling a cancellation poller.
var recursivePollAllowlist = map[string]string{
	"numconv.NumberToRadixString":                    "recurses at most once for negative numbers (depth <= 2)",
	"runtime/internal/heap.FuncProto.ClearShortcuts": "bounded by compiled function nesting depth",
	"runtime/internal/heap.newLargeClosureObject":    "recurses at most once when ncopied > 8 (depth <= 2)",
	"runtime/engine.ExecutionContext.invokeNative":   "bounded by maxNatives call stack limit",
	"unorm.appendDecomposed":                         "bounded by Unicode canonical/compatibility decomposition depth (<= 4)",
	"intl/collate.tailoringOf":                       "bounded by CLDR locale parent inheritance chain depth (<= 5)",
	"intl/date.Formatter.name":                       "recurses at most once falling back from standalone to format (depth <= 2)",
}

// TestRecursiveFunctionPolling builds the static direct call graph across all non-test functions
// in the module, finds all recursive strongly connected components (Tarjan's SCC), and verifies
// that each recursive SCC either polls for cancellation or is allowlisted with a documented bound.
func TestRecursiveFunctionPolling(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {

		pollFuncs := map[types.Object]bool{}
		for _, name := range []string{
			"agent.Poll",
			"Poller.Poll",
			"agent.PollAt",
			"agent.PollStep",
			"PollerPollAtIndex",
			"ExecutionContext.proxyEnter",
		} {
			for _, obj := range prog.function(t, name) {
				pollFuncs[used(obj)] = true
			}
		}
		for _, fn := range pollPacerMethods(t, prog) {
			pollFuncs[used(fn)] = true
		}
		// Also recognize interface poll.Poller.Poll, poll.Mode.Poll, and poll.Step calls as polling.
		for _, p := range prog.pkgs {
			if p.path == modulePath+"/internal/poll" {
				for _, ifaceName := range []string{"Poller", "Mode"} {
					if tn, ok := p.pkg.Scope().Lookup(ifaceName).(*types.TypeName); ok {
						if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
							for m := range iface.Methods() {
								if m.Name() == "Poll" {
									pollFuncs[used(m)] = true
								}
							}
						}
					}
				}
				if fn, ok := p.pkg.Scope().Lookup("Step").(*types.Func); ok {
					pollFuncs[used(fn)] = true
				}
				break
			}
		}
		seenPollNames := map[string]bool{}

		type funcNode struct {
			obj   *types.Func
			owner string
			pos   string
			polls bool
			calls []*types.Func
		}
		nodes := map[*types.Func]*funcNode{}
		var order []*types.Func

		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil || isDebugOrValidateFunc(&p, file, fn) {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					owner := shortOwner(&p, fn)
					if packageLocalPollStepNames[owner] {
						pollFuncs[fobj] = true
						seenPollNames[owner] = true
					}
					nodes[fobj] = &funcNode{
						obj:   fobj,
						owner: owner,
						pos:   p.fset.Position(fn.Pos()).String(),
					}
					order = append(order, fobj)
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(packageLocalPollStepNames)) {
			if !seenPollNames[name] {
				t.Errorf("packageLocalPollStepNames[%q] does not match any symbol", name)
			}
		}

		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil || isDebugOrValidateFunc(&p, file, fn) {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					nd := nodes[fobj]
					if nd == nil {
						continue
					}
					seenCall := map[*types.Func]bool{}
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						var id *ast.Ident
						switch fun := ast.Unparen(call.Fun).(type) {
						case *ast.Ident:
							id = fun
						case *ast.SelectorExpr:
							id = fun.Sel
						case *ast.IndexExpr:
							if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
								id = sel.Sel
							} else if ident, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
								id = ident
							}
						case *ast.IndexListExpr:
							if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
								id = sel.Sel
							} else if ident, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
								id = ident
							}
						}
						if id == nil {
							return true
						}
						obj := used(p.info.Uses[id])
						if pollFuncs[obj] {
							nd.polls = true
						}
						// Calling a func() parameter or field named poll counts as polling.
						if v, ok := obj.(*types.Var); ok && v.Name() == "poll" {
							if sig, ok := v.Type().Underlying().(*types.Signature); ok && sig.Params().Len() == 0 && sig.Results().Len() == 0 {
								nd.polls = true
							}
						}
						if callee, ok := obj.(*types.Func); ok && nodes[callee] != nil {
							if !seenCall[callee] {
								seenCall[callee] = true
								nd.calls = append(nd.calls, callee)
							}
						}
						return true
					})
				}
			}
		}

		// Tarjan's strongly connected components algorithm.
		var (
			index   = 1
			indices = map[*types.Func]int{}
			lowlink = map[*types.Func]int{}
			onStack = map[*types.Func]bool{}
			stack   []*types.Func
			sccs    [][]*types.Func
		)
		var strongConnect func(v *types.Func)
		strongConnect = func(v *types.Func) {
			indices[v] = index
			lowlink[v] = index
			index++
			stack = append(stack, v)
			onStack[v] = true
			for _, w := range nodes[v].calls {
				if indices[w] == 0 {
					strongConnect(w)
					if lowlink[w] < lowlink[v] {
						lowlink[v] = lowlink[w]
					}
				} else if onStack[w] {
					if indices[w] < lowlink[v] {
						lowlink[v] = indices[w]
					}
				}
			}
			if lowlink[v] == indices[v] {
				var scc []*types.Func
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					scc = append(scc, w)
					if w == v {
						break
					}
				}
				sccs = append(sccs, scc)
			}
		}
		for _, f := range order {
			if indices[f] == 0 {
				strongConnect(f)
			}
		}

		usedAllow := map[string]bool{}
		for _, scc := range sccs {
			isRecursive := len(scc) > 1
			if len(scc) == 1 {
				if slices.Contains(nodes[scc[0]].calls, scc[0]) {
					isRecursive = true
				}
			}
			if !isRecursive {
				continue
			}
			// Check if any function in the SCC polls directly or calls a non-SCC helper that polls?
			// Keep it strict: at least one function in the SCC invokes a polling mechanism directly
			// (or calls a direct 1-hop helper that polls).
			polled := false
			for _, f := range scc {
				if nodes[f].polls {
					polled = true
					break
				}
			}
			if polled {
				continue
			}
			allAllowed := true
			for _, f := range scc {
				owner := nodes[f].owner
				if recursivePollAllowlist[owner] != "" {
					usedAllow[owner] = true
				} else {
					allAllowed = false
				}
			}
			if !allAllowed {
				var names []string
				for _, f := range scc {
					names = append(names, nodes[f].owner)
				}
				slices.Sort(names)
				t.Errorf("%s: unpolled recursive SCC: %s", nodes[scc[0]].pos, strings.Join(names, ", "))
			}
		}
		for _, name := range slices.Sorted(maps.Keys(recursivePollAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no recursivePollAllowlist entry", name)
			}
		}
	})
}

// TestRecursiveFunctionDepthBound checks that every synchronous recursive strongly connected
// component across non-test runtime packages either passes through an explicit recursion-depth
// guard or is annotated with //ekuma:bounded-recursion on each participating function.
func TestRecursiveFunctionDepthBound(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {

		// Functions that directly enforce an explicit recursion-depth counter on entry.
		depthGuardBoundary := map[string]bool{
			"runtime/engine.ExecutionContext.runFrame":     true,
			"runtime/engine.ExecutionContext.invokeNative": true,
			"json.reviver.internalize":                     true,
		}
		// Leaf depth-guard helpers whose direct callers enforce the counter before recursing.
		depthGuardHelpers := map[string]bool{
			"parser.parser.enter":                        true,
			"regexp.parser.enter":                        true,
			"runtime/engine.agent.pushFrame":             true,
			"runtime/engine.ExecutionContext.pushNative": true,
			"runtime/engine.ExecutionContext.proxyEnter": true,
			"runtime/engine.generator.resume":            true,
			"json.writer.enter":                          true,
			"ekuma.enterContainerMode":                   true,
		}
		// Async job-queuing sinks whose callback arguments run in a later job, not on the current Go stack.
		asyncCallbackSinks := map[string]bool{
			"runtime/engine.ExecutionContext.Await":          true,
			"runtime/engine.ExecutionContext.QueueMicrotask": true,
		}

		type funcNode struct {
			obj     *types.Func
			owner   string
			pos     string
			file    *ast.File
			decl    *ast.FuncDecl
			guarded bool
			calls   []*types.Func
		}
		nodes := map[*types.Func]*funcNode{}
		helperObjs := map[*types.Func]bool{}
		asyncSinkObjs := map[*types.Func]bool{}
		seenBoundary := map[string]bool{}
		seenHelpers := map[string]bool{}
		seenAsyncSinks := map[string]bool{}
		var order []*types.Func

		var dirs *directiveIndex
		var resolveCapObj *types.Func
		var heapUndefinedObj types.Object
		for _, p := range prog.pkgs {
			if p.path == storagePath {
				heapUndefinedObj = p.pkg.Scope().Lookup("Undefined")
			}
			if !isRuntimeModulePkg(p.path) {
				continue
			}
			if dirs == nil {
				dirs = newDirectiveIndex(p.fset)
			}
			for _, file := range p.files {
				dirs.addFile(file)
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil || isDebugOrValidateFunc(&p, file, fn) {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					owner := shortOwner(&p, fn)
					if owner == "runtime/engine.ExecutionContext.ResolveCapability" {
						resolveCapObj = fobj
					}
					if depthGuardBoundary[owner] {
						seenBoundary[owner] = true
					}
					if depthGuardHelpers[owner] {
						helperObjs[fobj] = true
						seenHelpers[owner] = true
					}
					if asyncCallbackSinks[owner] {
						asyncSinkObjs[fobj] = true
						seenAsyncSinks[owner] = true
					}
					nodes[fobj] = &funcNode{
						obj:     fobj,
						owner:   owner,
						pos:     p.fset.Position(fn.Pos()).String(),
						file:    file,
						decl:    fn,
						guarded: depthGuardBoundary[owner],
					}
					order = append(order, fobj)
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(depthGuardBoundary)) {
			if !seenBoundary[name] {
				t.Errorf("depthGuardBoundary entry %s not found", name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(depthGuardHelpers)) {
			if !seenHelpers[name] {
				t.Errorf("depthGuardHelpers entry %s not found", name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(asyncCallbackSinks)) {
			if !seenAsyncSinks[name] {
				t.Errorf("asyncCallbackSinks entry %s not found", name)
			}
		}

		for _, p := range prog.pkgs {
			if !isRuntimeModulePkg(p.path) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil || isDebugOrValidateFunc(&p, file, fn) {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					nd := nodes[fobj]
					if nd == nil {
						continue
					}
					seenCall := map[*types.Func]bool{}
					var inspectNode func(root ast.Node)
					inspectNode = func(root ast.Node) {
						ast.Inspect(root, func(n ast.Node) bool {
							call, ok := n.(*ast.CallExpr)
							if !ok {
								return true
							}
							var id *ast.Ident
							switch fun := ast.Unparen(call.Fun).(type) {
							case *ast.Ident:
								id = fun
							case *ast.SelectorExpr:
								id = fun.Sel
							case *ast.IndexExpr:
								if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
									id = sel.Sel
								} else if ident, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
									id = ident
								}
							case *ast.IndexListExpr:
								if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
									id = sel.Sel
								} else if ident, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
									id = ident
								}
							}
							if id == nil {
								return true
							}
							callee, ok := used(p.info.Uses[id]).(*types.Func)
							if !ok {
								return true
							}
							if helperObjs[callee] {
								nd.guarded = true
							}
							// ResolveCapability(c, heap.Undefined) settles with a primitive and
							// never reads .then, so it cannot form an unguarded synchronous cycle.
							if callee == resolveCapObj && heapUndefinedObj != nil && len(call.Args) >= 2 {
								var valID *ast.Ident
								switch a := ast.Unparen(call.Args[1]).(type) {
								case *ast.Ident:
									valID = a
								case *ast.SelectorExpr:
									valID = a.Sel
								}
								if valID != nil && used(p.info.Uses[valID]) == heapUndefinedObj {
									return true
								}
							}
							if nodes[callee] != nil && !seenCall[callee] {
								seenCall[callee] = true
								nd.calls = append(nd.calls, callee)
							}
							if asyncSinkObjs[callee] {
								inspectNode(call.Fun)
								for _, arg := range call.Args {
									if _, isLit := ast.Unparen(arg).(*ast.FuncLit); !isLit {
										inspectNode(arg)
									}
								}
								return false
							}
							return true
						})
					}
					inspectNode(fn.Body)
				}
			}
		}

		// Tarjan's SCC on the subgraph excluding depth-guarded boundary functions.
		var (
			index   = 1
			indices = map[*types.Func]int{}
			lowlink = map[*types.Func]int{}
			onStack = map[*types.Func]bool{}
			stack   []*types.Func
			sccs    [][]*types.Func
		)
		var strongConnect func(v *types.Func)
		strongConnect = func(v *types.Func) {
			indices[v] = index
			lowlink[v] = index
			index++
			stack = append(stack, v)
			onStack[v] = true
			for _, w := range nodes[v].calls {
				if nodes[w].guarded {
					continue
				}
				if indices[w] == 0 {
					strongConnect(w)
					if lowlink[w] < lowlink[v] {
						lowlink[v] = lowlink[w]
					}
				} else if onStack[w] {
					if indices[w] < lowlink[v] {
						lowlink[v] = indices[w]
					}
				}
			}
			if lowlink[v] == indices[v] {
				var scc []*types.Func
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					scc = append(scc, w)
					if w == v {
						break
					}
				}
				sccs = append(sccs, scc)
			}
		}
		for _, f := range order {
			if nodes[f].guarded {
				continue
			}
			if indices[f] == 0 {
				strongConnect(f)
			}
		}

		// isMaxDepthTreeType reports whether t is a parser/regexp maxDepth-bounded IR tree type.
		var isMaxDepthTreeType func(t types.Type) bool
		isMaxDepthTreeType = func(t types.Type) bool {
			if t == nil {
				return false
			}
			t = types.Unalias(t)
			switch u := t.(type) {
			case *types.Pointer:
				return isMaxDepthTreeType(u.Elem())
			case *types.Slice:
				return isMaxDepthTreeType(u.Elem())
			case *types.Named:
				obj := u.Obj()
				if obj == nil || obj.Pkg() == nil {
					return false
				}
				pkg := obj.Pkg().Path()
				name := obj.Name()
				if pkg == modulePath+"/internal/ast" {
					return true
				}
				if pkg == modulePath+"/internal/regexp" && name == "node" {
					return true
				}
				if pkg == modulePath+"/internal/bytecode" && name == "Func" {
					return true
				}
				if pkg == storagePath && name == "FuncProto" {
					return true
				}
			}
			return false
		}
		isMaxDepthTreeWalkFunc := func(f *types.Func) bool {
			sig, ok := f.Type().(*types.Signature)
			if !ok {
				return false
			}
			if recv := sig.Recv(); recv != nil {
				if isMaxDepthTreeType(recv.Type()) {
					return true
				}
				if nt := namedType(recv.Type()); nt != nil && nt.Obj().Pkg() != nil {
					pkg := nt.Obj().Pkg().Path()
					name := nt.Obj().Name()
					if (pkg == modulePath+"/internal/compiler" && (name == "fn" || name == "compiler")) ||
						(pkg == modulePath+"/internal/regexp" && name == "compiler") {
						return true
					}
				}
			}
			for param := range sig.Params().Variables() {
				if isMaxDepthTreeType(param.Type()) {
					return true
				}
			}
			return false
		}

		for _, scc := range sccs {
			isRecursive := len(scc) > 1
			if len(scc) == 1 && slices.Contains(nodes[scc[0]].calls, scc[0]) {
				isRecursive = true
			}
			if !isRecursive {
				continue
			}
			allTreeWalk := true
			for _, f := range scc {
				if !isMaxDepthTreeWalkFunc(f) {
					allTreeWalk = false
					break
				}
			}
			if allTreeWalk {
				continue
			}
			var unallowed []string
			for _, f := range scc {
				nd := nodes[f]
				if !dirs.consumeNode(nd.file, dirBoundedRecursion, nd.decl) {
					unallowed = append(unallowed, nd.owner+" ("+nd.pos+")")
				}
			}
			if len(unallowed) > 0 {
				slices.Sort(unallowed)
				t.Errorf("%s: unverified recursive SCC (not cut by a depth guard or //ekuma:bounded-recursion): %s", nodes[scc[0]].pos, strings.Join(unallowed, ", "))
			}
		}
		if dirs != nil {
			dirs.reportErrors(t, dirBoundedRecursion)
		}
	})
}

type contextFreeNoPollViolation struct {
	root      string
	forbidden string
	chain     []string
}

type triState uint8

const (
	triUnknown triState = iota
	triTrue
	triFalse
)

// analyzeContextFreeAPINoPoll runs static call-graph reachability from context-free exported APIs
// in modulePath to forbidden polling/execution targets, resolving generic poll.Mode instantiations
// with poll.Noop via go/types info.Instances.
func analyzeContextFreeAPINoPoll(
	t *testing.T,
	prog *program,
	forbidden map[*types.Func]string,
	storedCallbackSinks map[*types.Func]string,
	storedCallbackSinkNames []string,
	extraEdges map[*types.Func][]*types.Func,
	minRoots int,
) []contextFreeNoPollViolation {
	t.Helper()

	pkgByPath := map[string]*checkedPackage{}
	for i := range prog.pkgs {
		pkgByPath[prog.pkgs[i].path] = &prog.pkgs[i]
	}

	var pollerIfaceObj types.Object
	var pollerPollMethod *types.Func
	var allocChargerMethod *types.Func
	var modePollMethod *types.Func
	var noopTypeObj types.Object
	var activeTypeObj types.Object
	var activePollMethod *types.Func
	var enabledFuncObj *types.Func
	if pp := pkgByPath[modulePath+"/internal/poll"]; pp != nil {
		if tn, ok := pp.pkg.Scope().Lookup("Poller").(*types.TypeName); ok {
			pollerIfaceObj = tn
			if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
				for m := range iface.Methods() {
					if m.Name() == "Poll" {
						pollerPollMethod = m.Origin()
					}
				}
			}
		}
		if tn, ok := pp.pkg.Scope().Lookup("AllocCharger").(*types.TypeName); ok {
			if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
				for m := range iface.Methods() {
					if m.Name() == "ChargeAlloc" {
						allocChargerMethod = m.Origin()
					}
				}
			}
		}
		if tn, ok := pp.pkg.Scope().Lookup("Mode").(*types.TypeName); ok {
			if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
				for m := range iface.Methods() {
					if m.Name() == "Poll" {
						modePollMethod = m.Origin()
					}
				}
			}
		}
		if tn, ok := pp.pkg.Scope().Lookup("Noop").(*types.TypeName); ok {
			noopTypeObj = tn
		}
		if tn, ok := pp.pkg.Scope().Lookup("Active").(*types.TypeName); ok {
			activeTypeObj = tn
			if named, ok := tn.Type().(*types.Named); ok {
				for m := range named.Methods() {
					if m.Name() == "Poll" {
						activePollMethod = m.Origin()
					}
				}
			}
		}
		if fn, ok := pp.pkg.Scope().Lookup("Enabled").(*types.Func); ok {
			enabledFuncObj = fn.Origin()
		}
	}

	isContextParam := func(typ types.Type) bool {
		named, ok := types.Unalias(typ).(*types.Named)
		return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "context" && named.Obj().Name() == "Context"
	}

	type pollNodeKey struct {
		fn         *types.Func
		noopMask   uint64
		activeMask uint64
	}
	type funcDeclInfo struct {
		pkg   *checkedPackage
		decl  *ast.FuncDecl
		obj   *types.Func
		owner string
	}
	type funcNode struct {
		key   pollNodeKey
		owner string
		calls []pollNodeKey
		seen  map[pollNodeKey]bool
	}

	decls := map[*types.Func]*funcDeclInfo{}
	var declOrder []*types.Func
	nodes := map[pollNodeKey]*funcNode{}
	addEdge := func(from *funcNode, to pollNodeKey) {
		if to.fn == nil || from.seen[to] {
			return
		}
		from.seen[to] = true
		from.calls = append(from.calls, to)
	}

	var concreteTypes []types.Type
	var roots []*types.Func

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !strings.HasPrefix(p.path, modulePath) {
			continue
		}
		for _, file := range p.files {
			filename := p.fset.Position(file.Pos()).Filename
			if p.isValidationFile(file) || strings.HasSuffix(filename, "_test.go") {
				continue
			}
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						ts, ok := spec.(*ast.TypeSpec)
						if !ok {
							continue
						}
						tn, ok := p.info.Defs[ts.Name].(*types.TypeName)
						if !ok {
							continue
						}
						if _, isIface := tn.Type().Underlying().(*types.Interface); !isIface {
							concreteTypes = append(concreteTypes, tn.Type())
						}
					}
				case *ast.FuncDecl:
					if d.Body == nil {
						continue
					}
					fobj, ok := p.info.Defs[d.Name].(*types.Func)
					if !ok {
						continue
					}
					fobj = fobj.Origin()
					owner := shortOwner(p, d)
					decls[fobj] = &funcDeclInfo{
						pkg:   p,
						decl:  d,
						obj:   fobj,
						owner: owner,
					}
					declOrder = append(declOrder, fobj)
					if p.path == modulePath && ast.IsExported(d.Name.Name) {
						sig := fobj.Signature()
						exportedRoot := true
						if recv := sig.Recv(); recv != nil {
							if nt := namedType(recv.Type()); nt == nil || !ast.IsExported(nt.Obj().Name()) {
								exportedRoot = false
							}
						}
						if exportedRoot {
							hasCtx := false
							for v := range sig.Params().Variables() {
								if isContextParam(v.Type()) {
									hasCtx = true
									break
								}
							}
							if !hasCtx {
								roots = append(roots, fobj)
							}
						}
					}
				}
			}
		}
	}

	if len(roots) < minRoots {
		t.Fatalf("discovered only %d context-free ekuma roots, want >= %d", len(roots), minRoots)
	}

	ifaceImplCache := map[*types.Func][]*types.Func{}
	ifaceImpls := func(m *types.Func) []*types.Func {
		if impls, ok := ifaceImplCache[m]; ok {
			return impls
		}
		recv := m.Signature().Recv()
		if recv == nil {
			ifaceImplCache[m] = nil
			return nil
		}
		iface, ok := recv.Type().Underlying().(*types.Interface)
		if !ok {
			ifaceImplCache[m] = nil
			return nil
		}
		var impls []*types.Func
		seenImpl := map[*types.Func]bool{}
		addCandidate := func(typ types.Type) {
			if !types.Implements(typ, iface) {
				return
			}
			obj, _, _ := types.LookupFieldOrMethod(typ, false, m.Pkg(), m.Name())
			fn, ok := used(obj).(*types.Func)
			if !ok || (decls[fn] == nil && forbidden[fn] == "") || seenImpl[fn] {
				return
			}
			seenImpl[fn] = true
			impls = append(impls, fn)
		}
		for _, ct := range concreteTypes {
			addCandidate(ct)
			addCandidate(types.NewPointer(ct))
		}
		ifaceImplCache[m] = impls
		return impls
	}

	calleeIdent := func(expr ast.Expr) *ast.Ident {
		switch fun := ast.Unparen(expr).(type) {
		case *ast.Ident:
			return fun
		case *ast.SelectorExpr:
			return fun.Sel
		case *ast.IndexExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		case *ast.IndexListExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		}
		return nil
	}

	usedStoredSinks := map[string]bool{}

	isPollerIface := func(typ types.Type) bool {
		if pollerIfaceObj == nil || typ == nil {
			return false
		}
		named, ok := types.Unalias(typ).(*types.Named)
		return ok && named.Obj() == pollerIfaceObj
	}

	blockAlwaysReturns := func(b *ast.BlockStmt) bool {
		if b == nil || len(b.List) == 0 {
			return false
		}
		_, ok := b.List[len(b.List)-1].(*ast.ReturnStmt)
		return ok
	}

	var buildWorklist []pollNodeKey
	ensureNode := func(key pollNodeKey) *funcNode {
		if nd := nodes[key]; nd != nil {
			return nd
		}
		info := decls[key.fn]
		if info == nil {
			return nil
		}
		owner := info.owner
		if key.noopMask != 0 {
			owner += "[Noop]"
		} else if key.activeMask != 0 {
			owner += "[Active]"
		}
		nd := &funcNode{
			key:   key,
			owner: owner,
			seen:  map[pollNodeKey]bool{},
		}
		nodes[key] = nd
		buildWorklist = append(buildWorklist, key)
		return nd
	}

	for _, fobj := range declOrder {
		ensureNode(pollNodeKey{fn: fobj})
	}

	for len(buildWorklist) > 0 {
		key := buildWorklist[0]
		buildWorklist = buildWorklist[1:]
		nd := nodes[key]
		info := decls[key.fn]
		p := info.pkg
		fn := info.decl
		fobj := info.obj

		var noopParams map[*types.TypeParam]bool
		var activeParams map[*types.TypeParam]bool
		if tparams := fobj.Signature().TypeParams(); tparams != nil && (key.noopMask != 0 || key.activeMask != 0) {
			noopParams = map[*types.TypeParam]bool{}
			activeParams = map[*types.TypeParam]bool{}
			for idx := range min(tparams.Len(), 64) {
				if key.noopMask&(1<<uint(idx)) != 0 {
					noopParams[tparams.At(idx)] = true
				}
				if key.activeMask&(1<<uint(idx)) != 0 {
					activeParams[tparams.At(idx)] = true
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

		isActiveType := func(typ types.Type) bool {
			if typ == nil {
				return false
			}
			typ = types.Unalias(typ)
			if named, ok := typ.(*types.Named); ok {
				return activeTypeObj != nil && named.Obj() == activeTypeObj
			}
			if tp, ok := typ.(*types.TypeParam); ok {
				return activeParams[tp]
			}
			return false
		}

		var evalPollCond func(expr ast.Expr) triState
		evalPollCond = func(expr ast.Expr) triState {
			switch e := ast.Unparen(expr).(type) {
			case *ast.CallExpr:
				if enabledFuncObj != nil {
					if id := calleeIdent(e.Fun); id != nil {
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
					switch evalPollCond(e.X) {
					case triTrue:
						return triFalse
					case triFalse:
						return triTrue
					}
				}
			case *ast.BinaryExpr:
				switch e.Op {
				case token.LAND:
					l := evalPollCond(e.X)
					if l == triFalse {
						return triFalse
					}
					r := evalPollCond(e.Y)
					if r == triFalse {
						return triFalse
					}
					if l == triTrue && r == triTrue {
						return triTrue
					}
				case token.LOR:
					l := evalPollCond(e.X)
					if l == triTrue {
						return triTrue
					}
					r := evalPollCond(e.Y)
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

		addPollerType := func(typ types.Type) {
			if typ == nil || isPollerIface(typ) || isNoopType(typ) {
				return
			}
			if isActiveType(typ) {
				if activePollMethod != nil {
					addEdge(nd, pollNodeKey{fn: activePollMethod})
				}
				return
			}
			if obj, _, _ := types.LookupFieldOrMethod(typ, true, p.pkg, "Poll"); obj != nil {
				if target, ok := used(obj).(*types.Func); ok && target != pollerPollMethod && target != allocChargerMethod {
					if target == modePollMethod {
						for _, impl := range ifaceImpls(modePollMethod) {
							addEdge(nd, pollNodeKey{fn: impl})
						}
						return
					}
					addEdge(nd, pollNodeKey{fn: target})
				}
			}
		}
		addPollerExpr := func(expr ast.Expr) {
			if expr == nil {
				return
			}
			tv := p.info.Types[expr]
			if tv.IsNil() || tv.Type == nil {
				return
			}
			addPollerType(tv.Type)
		}

		var walk func(node ast.Node, curSig *types.Signature)
		walk = func(node ast.Node, curSig *types.Signature) {
			ast.Inspect(node, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.BlockStmt:
					for idx, stmt := range n.List {
						walk(stmt, curSig)
						ifStmt, ok := stmt.(*ast.IfStmt)
						if !ok {
							continue
						}
						var terminated bool
						switch evalPollCond(ifStmt.Cond) {
						case triTrue:
							terminated = blockAlwaysReturns(ifStmt.Body)
						case triFalse:
							if elseBlock, ok := ifStmt.Else.(*ast.BlockStmt); ok {
								terminated = blockAlwaysReturns(elseBlock)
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
						walk(n.Init, curSig)
					}
					walk(n.Cond, curSig)
					switch evalPollCond(n.Cond) {
					case triFalse:
						if n.Else != nil {
							walk(n.Else, curSig)
						}
					case triTrue:
						walk(n.Body, curSig)
					default:
						walk(n.Body, curSig)
						if n.Else != nil {
							walk(n.Else, curSig)
						}
					}
					return false
				case *ast.ForStmt:
					if n.Init != nil {
						walk(n.Init, curSig)
					}
					if n.Cond != nil {
						walk(n.Cond, curSig)
						if evalPollCond(n.Cond) == triFalse {
							return false
						}
					}
					if n.Post != nil {
						walk(n.Post, curSig)
					}
					walk(n.Body, curSig)
					return false
				case *ast.BinaryExpr:
					if n.Op == token.LAND && evalPollCond(n.X) == triFalse {
						walk(n.X, curSig)
						return false
					}
					if n.Op == token.LOR && evalPollCond(n.X) == triTrue {
						walk(n.X, curSig)
						return false
					}
				case *ast.FuncLit:
					sig, _ := p.info.TypeOf(n).Underlying().(*types.Signature)
					walk(n.Body, sig)
					return false
				case *ast.SelectorExpr:
					if modePollMethod != nil {
						if sel, ok := p.info.Selections[n]; ok {
							if target, ok := used(sel.Obj()).(*types.Func); ok && target == modePollMethod {
								walk(n.X, curSig)
								if isNoopType(sel.Recv()) {
									return false
								}
								if isActiveType(sel.Recv()) {
									if activePollMethod != nil {
										addEdge(nd, pollNodeKey{fn: activePollMethod})
									}
									return false
								}
								for _, impl := range ifaceImpls(modePollMethod) {
									addEdge(nd, pollNodeKey{fn: impl})
								}
								return false
							}
						}
					}
				case *ast.CallExpr:
					if id := calleeIdent(n.Fun); id != nil {
						if callee, ok := used(p.info.Uses[id]).(*types.Func); ok {
							if sinkName := storedCallbackSinks[callee]; sinkName != "" {
								usedStoredSinks[sinkName] = true
								addEdge(nd, pollNodeKey{fn: callee})
								// Inspect the receiver/callee expression but skip stored callback arguments.
								walk(n.Fun, curSig)
								return false
							}
						}
					}
					// Widening a concrete non-nil value to poll.Poller (via conversion or call argument)
					// can invoke its Poll method.
					if pollerIfaceObj != nil {
						if p.info.Types[n.Fun].IsType() {
							if isPollerIface(p.info.TypeOf(n.Fun)) && len(n.Args) == 1 {
								addPollerExpr(n.Args[0])
							}
						} else if sig, ok := p.info.TypeOf(n.Fun).Underlying().(*types.Signature); ok {
							params := sig.Params()
							if len(n.Args) == 1 && params.Len() > 1 {
								if tup, ok := p.info.TypeOf(n.Args[0]).(*types.Tuple); ok {
									for idx := range min(params.Len(), tup.Len()) {
										if isPollerIface(params.At(idx).Type()) {
											addPollerType(tup.At(idx).Type())
										}
									}
								}
							} else {
								for idx, arg := range n.Args {
									var pt types.Type
									if sig.Variadic() && idx >= params.Len()-1 {
										if sl, ok := params.At(params.Len() - 1).Type().(*types.Slice); ok {
											pt = sl.Elem()
										}
									} else if idx < params.Len() {
										pt = params.At(idx).Type()
									}
									if isPollerIface(pt) {
										addPollerExpr(arg)
									}
								}
							}
						}
					}
				case *ast.AssignStmt:
					if pollerIfaceObj != nil {
						if len(n.Lhs) == len(n.Rhs) {
							for idx := range n.Lhs {
								if isPollerIface(p.info.TypeOf(n.Lhs[idx])) {
									addPollerExpr(n.Rhs[idx])
								}
							}
						} else if len(n.Rhs) == 1 {
							if tup, ok := p.info.TypeOf(n.Rhs[0]).(*types.Tuple); ok {
								for idx := range min(len(n.Lhs), tup.Len()) {
									if isPollerIface(p.info.TypeOf(n.Lhs[idx])) {
										addPollerType(tup.At(idx).Type())
									}
								}
							}
						}
					}
				case *ast.ValueSpec:
					if pollerIfaceObj != nil && n.Type != nil && isPollerIface(p.info.TypeOf(n.Type)) {
						if len(n.Names) == len(n.Values) {
							for _, val := range n.Values {
								addPollerExpr(val)
							}
						} else if len(n.Values) == 1 {
							if tup, ok := p.info.TypeOf(n.Values[0]).(*types.Tuple); ok {
								for idx := range min(len(n.Names), tup.Len()) {
									addPollerType(tup.At(idx).Type())
								}
							}
						}
					}
				case *ast.ReturnStmt:
					if pollerIfaceObj != nil && curSig != nil {
						res := curSig.Results()
						if len(n.Results) == res.Len() {
							for idx, expr := range n.Results {
								if isPollerIface(res.At(idx).Type()) {
									addPollerExpr(expr)
								}
							}
						} else if len(n.Results) == 1 && res.Len() > 1 {
							if tup, ok := p.info.TypeOf(n.Results[0]).(*types.Tuple); ok {
								for idx := range min(res.Len(), tup.Len()) {
									if isPollerIface(res.At(idx).Type()) {
										addPollerType(tup.At(idx).Type())
									}
								}
							}
						}
					}
				case *ast.CompositeLit:
					if pollerIfaceObj != nil {
						if typ := p.info.TypeOf(n); typ != nil {
							switch ut := typ.Underlying().(type) {
							case *types.Struct:
								for idx, elt := range n.Elts {
									if kv, ok := elt.(*ast.KeyValueExpr); ok {
										if isPollerIface(p.info.TypeOf(kv.Key)) {
											addPollerExpr(kv.Value)
										}
									} else if idx < ut.NumFields() && isPollerIface(ut.Field(idx).Type()) {
										addPollerExpr(elt)
									}
								}
							case *types.Slice:
								if isPollerIface(ut.Elem()) {
									for _, elt := range n.Elts {
										if kv, ok := elt.(*ast.KeyValueExpr); ok {
											addPollerExpr(kv.Value)
										} else {
											addPollerExpr(elt)
										}
									}
								}
							case *types.Array:
								if isPollerIface(ut.Elem()) {
									for _, elt := range n.Elts {
										if kv, ok := elt.(*ast.KeyValueExpr); ok {
											addPollerExpr(kv.Value)
										} else {
											addPollerExpr(elt)
										}
									}
								}
							case *types.Map:
								keyPoller := isPollerIface(ut.Key())
								valPoller := isPollerIface(ut.Elem())
								if keyPoller || valPoller {
									for _, elt := range n.Elts {
										if kv, ok := elt.(*ast.KeyValueExpr); ok {
											if keyPoller {
												addPollerExpr(kv.Key)
											}
											if valPoller {
												addPollerExpr(kv.Value)
											}
										}
									}
								}
							}
						}
					}
				case *ast.SendStmt:
					if pollerIfaceObj != nil {
						if ch, ok := p.info.TypeOf(n.Chan).Underlying().(*types.Chan); ok && isPollerIface(ch.Elem()) {
							addPollerExpr(n.Value)
						}
					}
				case *ast.Ident:
					if target, ok := used(p.info.Uses[n]).(*types.Func); ok {
						var targetMask uint64
						var targetActiveMask uint64
						if inst, ok := p.info.Instances[n]; ok && inst.TypeArgs != nil {
							for idx := range min(inst.TypeArgs.Len(), 64) {
								if isNoopType(inst.TypeArgs.At(idx)) {
									targetMask |= 1 << uint(idx)
								} else if isActiveType(inst.TypeArgs.At(idx)) {
									targetActiveMask |= 1 << uint(idx)
								}
							}
						}
						targetKey := pollNodeKey{
							fn:         target,
							noopMask:   targetMask,
							activeMask: targetActiveMask,
						}
						if decls[target] != nil || forbidden[target] != "" {
							addEdge(nd, targetKey)
							if decls[target] != nil {
								ensureNode(targetKey)
							}
						}
						if target != pollerPollMethod && target != allocChargerMethod {
							if recv := target.Signature().Recv(); recv != nil {
								if _, isIface := recv.Type().Underlying().(*types.Interface); isIface {
									for _, impl := range ifaceImpls(target) {
										addEdge(nd, pollNodeKey{fn: impl})
									}
								}
							}
						}
					}
				}
				return true
			})
		}
		walk(fn.Body, fobj.Signature())
	}

	for _, name := range storedCallbackSinkNames {
		if !usedStoredSinks[name] {
			t.Errorf("%s needs no storedCallbackSinks entry", name)
		}
	}

	for from, targets := range extraEdges {
		nd := nodes[pollNodeKey{fn: from}]
		if nd == nil {
			t.Fatalf("node missing for %s", from.FullName())
		}
		for _, target := range targets {
			addEdge(nd, pollNodeKey{fn: target})
		}
	}

	nameOf := func(k pollNodeKey) string {
		if nd := nodes[k]; nd != nil {
			return nd.owner
		}
		if name := forbidden[k.fn]; name != "" {
			return name
		}
		return k.fn.FullName()
	}

	slices.SortFunc(roots, func(a, b *types.Func) int {
		return strings.Compare(nameOf(pollNodeKey{fn: a}), nameOf(pollNodeKey{fn: b}))
	})

	var violations []contextFreeNoPollViolation
	for _, root := range roots {
		rootKey := pollNodeKey{fn: root}
		parent := map[pollNodeKey]pollNodeKey{rootKey: {}}
		queue := []pollNodeKey{rootKey}
		var hit pollNodeKey
		for len(queue) > 0 && hit.fn == nil {
			cur := queue[0]
			queue = queue[1:]
			if forbidden[cur.fn] != "" {
				hit = cur
				break
			}
			nd := nodes[cur]
			if nd == nil {
				continue
			}
			for _, next := range nd.calls {
				if _, seen := parent[next]; seen {
					continue
				}
				parent[next] = cur
				if forbidden[next.fn] != "" {
					hit = next
					break
				}
				queue = append(queue, next)
			}
		}
		if hit.fn != nil {
			var chain []string
			for cur := hit; cur.fn != nil; cur = parent[cur] {
				chain = append(chain, nameOf(cur))
			}
			slices.Reverse(chain)
			violations = append(violations, contextFreeNoPollViolation{
				root:      nameOf(rootKey),
				forbidden: forbidden[hit.fn],
				chain:     chain,
			})
		}
	}
	return violations
}

// TestContextFreeAPINoPoll proves via static call-graph reachability that exported ekuma
// functions and methods without a context.Context parameter cannot synchronously poll for
// cancellation, throw a JavaScript exception, or enter JavaScript execution.
func TestContextFreeAPINoPoll(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		pkgByPath := map[string]*checkedPackage{}
		for i := range prog.pkgs {
			pkgByPath[prog.pkgs[i].path] = &prog.pkgs[i]
		}

		lookupPkgFunc := func(relPkg, name string) *types.Func {
			p := pkgByPath[modulePath+"/"+relPkg]
			if p == nil {
				t.Fatalf("package %s not found", relPkg)
			}
			fn, ok := p.pkg.Scope().Lookup(name).(*types.Func)
			if !ok {
				t.Fatalf("%s.%s not found", relPkg, name)
			}
			return fn.Origin()
		}

		// ResumeInterruption propagates an already raised signal without observing pending requests.
		forbiddenNames := []string{
			"Poller.Poll",
			"Poller.ChargeAlloc",
			"Poller.ChargeWork",
			"PollerPollAtIndex",
			"PollerFinishPollAt",
			"PollerRaise",
			"agent.Poll",
			"agent.ChargeAlloc",
			"agent.ChargeWork",
			"agent.PollAt",
			"agent.FinishPollAt",
			"agent.PollStep",
			"agent.Throw",
			"ExecutionContext.runFrame",
			"ExecutionContext.callNative",
			"ExecutionContext.invokeNative",
			"agent.exec",
			"agent.execFast",
			"agent.InitLazyObject",
		}
		forbidden := map[*types.Func]string{}
		for _, name := range forbiddenNames {
			for _, obj := range prog.function(t, name) {
				if fn, ok := used(obj).(*types.Func); ok {
					forbidden[fn] = name
				}
			}
		}

		storedCallbackSinkNames := []string{
			"agent.SetClock",
			"agent.SetHostUnhandledRejection",
			"agent.SetHostLoadImportedModule",
			"agent.SetHostGetImportMetaProperties",
			"ExecutionContext.SetJSONParser",
		}
		storedCallbackSinks := map[*types.Func]string{}
		for _, name := range storedCallbackSinkNames {
			for _, obj := range prog.function(t, name) {
				if fn, ok := used(obj).(*types.Func); ok {
					storedCallbackSinks[fn] = name
				}
			}
		}

		// Wire lazy built-in initialization hooks explicitly from ExecutionContext.initBuiltinFamily.
		lazyInitTargets := []*types.Func{
			lookupPkgFunc("internal/builtin", "Install"),
			lookupPkgFunc("internal/builtin", "initFamily"),
			lookupPkgFunc("internal/builtin/intl", "InstallNamespace"),
			lookupPkgFunc("internal/builtin/intl", "InitStringLocale"),
			lookupPkgFunc("internal/builtin/intl", "InitTemporalToLocaleString"),
		}
		extraEdges := map[*types.Func][]*types.Func{}
		for _, obj := range prog.function(t, "ExecutionContext.initBuiltinFamily") {
			if fn, ok := used(obj).(*types.Func); ok {
				extraEdges[fn] = lazyInitTargets
			}
		}

		for _, v := range analyzeContextFreeAPINoPoll(t, prog, forbidden, storedCallbackSinks, storedCallbackSinkNames, extraEdges, 50) {
			t.Errorf("context-free API %s reaches forbidden %s: %s", v.root, v.forbidden, strings.Join(v.chain, " > "))
		}
	})
}

type mapImporter map[string]*types.Package

func (m mapImporter) Import(path string) (*types.Package, error) {
	return m[path], nil
}

// TestContextFreeAPINoPollGenerics verifies that analyzeContextFreeAPINoPoll accepts generic
// poll.Mode helpers instantiated with poll.Noop while still rejecting instantiations with
// concrete pollers, poll.Active, or unconditional forbidden calls.
func TestContextFreeAPINoPollGenerics(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	type srcPkg struct {
		path string
		src  string
	}
	sources := []srcPkg{
		{
			path: modulePath + "/internal/poll",
			src: `package poll
type Poller interface { Poll() }
type Mode interface { Poll(); isPollMode() }
type Token struct{}
func (Token) isPollMode() {}
type Noop struct{}
func (Noop) Poll() {}
func (Noop) isPollMode() {}
type Active struct { Poller Poller }
func (a Active) Poll() { if a.Poller != nil { a.Poller.Poll() } }
func (Active) isPollMode() {}
func Enabled[P Mode]() bool {
	var zero P
	_, noop := any(zero).(Noop)
	return !noop
}
type Pacer struct { steps int }
func Step[P Mode](pacer *Pacer, p P) {
	pacer.steps++
	if pacer.steps >= 1 {
		pacer.steps = 0
		p.Poll()
	}
}
func Work(p Poller, bytes int) {
	if p != nil && bytes > 0 {
		p.Poll()
	}
}
func Flush[P Mode](pacer *Pacer, p P) {
	steps := pacer.steps
	pacer.steps = 0
	if !Enabled[P]() || steps <= 0 {
		return
	}
	Work(p, steps)
}
`,
		},
		{
			path: modulePath + "/internal/heap",
			src: `package heap
import "github.com/hajimehoshi/ekuma/internal/poll"
type Poller struct { poll.Token }
func (p *Poller) Poll() {}
func RealHelper(p *Poller) { p.Poll() }
func SubGeneric[P poll.Mode](p P) {
	if !poll.Enabled[P]() {
		return
	}
	p.Poll()
}
func GenericHelper[P poll.Mode](p P, real *Poller) {
	var pacer poll.Pacer
	poll.Step(&pacer, p)
	p.Poll()
	if poll.Enabled[P]() {
		RealHelper(real)
	}
	SubGeneric(p)
	poll.Flush(&pacer, p)
}
func GenericFlushOnly[P poll.Mode](p P) {
	var pacer poll.Pacer
	poll.Step(&pacer, p)
	poll.Flush(&pacer, p)
}
func LeakyGenericHelper[P poll.Mode](p P, real *Poller) {
	p.Poll()
	RealHelper(real)
}
`,
		},
		{
			path: modulePath,
			src: `package ekuma
import (
	"github.com/hajimehoshi/ekuma/internal/heap"
	"github.com/hajimehoshi/ekuma/internal/poll"
)
func SafeNoop(r *heap.Poller) {
	heap.GenericHelper(poll.Noop{}, r)
	heap.GenericFlushOnly(poll.Noop{})
}
func BadConcretePoller(r *heap.Poller) {
	heap.GenericHelper(r, r)
}
func BadActivePoller(r *heap.Poller) {
	heap.GenericHelper(poll.Active{Poller: r}, r)
}
func BadEmptyActive(r *heap.Poller) {
	heap.GenericHelper(poll.Active{}, r)
}
func BadFlushConcrete(r *heap.Poller) {
	heap.GenericFlushOnly(r)
}
func BadFlushActive(r *heap.Poller) {
	heap.GenericFlushOnly(poll.Active{Poller: r})
}
func BadLeakyNoop(r *heap.Poller) {
	heap.LeakyGenericHelper(poll.Noop{}, r)
}
`,
		},
	}

	imported := mapImporter{}
	var pkgs []checkedPackage
	for _, sp := range sources {
		f, err := parser.ParseFile(fset, sp.path+".go", sp.src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", sp.path, err)
		}
		info := &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Instances:  map[*ast.Ident]types.Instance{},
		}
		cfg := types.Config{
			Importer: imported,
		}
		pkg, err := cfg.Check(sp.path, fset, []*ast.File{f}, info)
		if err != nil {
			t.Fatalf("typecheck %s: %v", sp.path, err)
		}
		imported[sp.path] = pkg
		pkgs = append(pkgs, checkedPackage{
			path:  sp.path,
			fset:  fset,
			files: []*ast.File{f},
			pkg:   pkg,
			info:  *info,
		})
	}

	heapPkg := imported[modulePath+"/internal/heap"]
	pollerType := heapPkg.Scope().Lookup("Poller").Type()
	pollObj, _, _ := types.LookupFieldOrMethod(types.NewPointer(pollerType), false, heapPkg, "Poll")
	pollerPollFn := used(pollObj).(*types.Func)

	prog := &program{pkgs: pkgs}
	violations := analyzeContextFreeAPINoPoll(
		t,
		prog,
		map[*types.Func]string{pollerPollFn: "Poller.Poll"},
		nil,
		nil,
		nil,
		5,
	)

	got := map[string]bool{}
	for _, v := range violations {
		got[v.root] = true
	}
	wantFail := []string{
		"ekuma.BadConcretePoller",
		"ekuma.BadActivePoller",
		"ekuma.BadEmptyActive",
		"ekuma.BadFlushConcrete",
		"ekuma.BadFlushActive",
		"ekuma.BadLeakyNoop",
	}
	for _, name := range wantFail {
		if !got[name] {
			t.Errorf("expected violation for %s, got none (violations: %+v)", name, violations)
		}
	}
	if got["ekuma.SafeNoop"] {
		t.Errorf("unexpected violation for ekuma.SafeNoop (violations: %+v)", violations)
	}
}

// chunkAccountingChecker determines which functions participate in cooperative polling or
// cumulative work charging, either directly, via a 1-hop helper, or as an unexported helper
// whose intra-package callers are all accounted.
type chunkAccountingChecker struct {
	accounted map[*types.Func]bool
}

func newChunkAccountingChecker(t *testing.T, prog *program) *chunkAccountingChecker {
	t.Helper()

	directAccounted := map[types.Object]bool{}
	for _, name := range []string{
		"agent.Poll",
		"agent.PollAt",
		"agent.FinishPollAt",
		"agent.PollStep",
		"agent.ChargeAlloc",
		"agent.ChargeWork",
		"agent.pushFrame",
		"Poller.Poll",
		"Poller.ChargeAlloc",
		"Poller.ChargeWork",
		"PollerPollAtIndex",
		"PollerFinishPollAt",
		"PollerChargeAlloc",
		"ExecutionContext.proxyEnter",
		"ExecutionContext.RunJobs",
		"generator.resume",
		"Context.ChargeAlloc",
		"Context.ChargeWork",
		"ComparisonBudget.Charge",
		"WatchdogPoller.ChargeAlloc",
	} {
		for _, obj := range prog.function(t, name) {
			directAccounted[used(obj)] = true
		}
	}
	for _, fn := range pollPacerMethods(t, prog) {
		directAccounted[used(fn)] = true
	}
	for _, p := range prog.pkgs {
		switch p.path {
		case modulePath + "/internal/poll":
			for _, ifaceName := range []string{"Poller", "Mode"} {
				if tn, ok := p.pkg.Scope().Lookup(ifaceName).(*types.TypeName); ok {
					if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
						for m := range iface.Methods() {
							if m.Name() == "Poll" {
								directAccounted[used(m)] = true
							}
						}
					}
				}
			}
			if tn, ok := p.pkg.Scope().Lookup("AllocCharger").(*types.TypeName); ok {
				if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
					for m := range iface.Methods() {
						if m.Name() == "ChargeAlloc" {
							directAccounted[used(m)] = true
						}
					}
				}
			}
			for _, typeName := range []string{"Func", "Active"} {
				if tn, ok := p.pkg.Scope().Lookup(typeName).(*types.TypeName); ok {
					if named, ok := tn.Type().(*types.Named); ok {
						for m := range named.Methods() {
							if m.Name() == "Poll" || m.Name() == "ChargeAlloc" {
								directAccounted[used(m)] = true
							}
						}
					}
				}
			}
			for _, fnName := range []string{
				"Step", "Steps", "Flush", "Work", "chargeWork",
				"BeforeAllocBytes", "BeforeAllocFor",
				"chargeAllocBytes", "chargeAllocElems",
				"MakeSlice", "MakeSliceCap", "MakeMap",
				"Append", "AppendSlice", "AppendString",
				"Copy", "CopyString", "Clear", "Ranges",
				"ShrinkSlice", "ShrinkMap", "ShrinkMapMode", "SortFunc",
			} {
				if fn, ok := p.pkg.Scope().Lookup(fnName).(*types.Func); ok {
					directAccounted[used(fn)] = true
				}
			}
		case modulePath + "/internal/wtf8":
			if fn, ok := p.pkg.Scope().Lookup("Chunks").(*types.Func); ok {
				directAccounted[used(fn)] = true
			}
		}
	}

	calleeIdent := func(expr ast.Expr) *ast.Ident {
		switch fun := ast.Unparen(expr).(type) {
		case *ast.Ident:
			return fun
		case *ast.SelectorExpr:
			return fun.Sel
		case *ast.IndexExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		case *ast.IndexListExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		}
		return nil
	}

	isDirectCall := func(p *checkedPackage, call *ast.CallExpr, set map[types.Object]bool) bool {
		id := calleeIdent(call.Fun)
		if id == nil {
			return false
		}
		obj := used(p.info.Uses[id])
		if set[obj] {
			return true
		}
		if v, ok := obj.(*types.Var); ok && v.Name() == "poll" {
			if sig, ok := v.Type().Underlying().(*types.Signature); ok && sig.Params().Len() == 0 && sig.Results().Len() == 0 {
				return true
			}
		}
		return false
	}

	// Register package-local polling/work helpers.
	var execFastObj *types.Func
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !strings.HasPrefix(p.path, modulePath) {
			continue
		}
		for _, file := range p.files {
			if p.isValidationFile(file) {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				fobj, ok := p.info.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				owner := shortOwner(p, fn)
				if packageLocalPollStepNames[owner] {
					directAccounted[used(fobj)] = true
				}
				switch owner {
				case "runtime/engine.agent.execFast":
					execFastObj = fobj.Origin()
				case "parser.parser.next", "parser.parser.eat",
					"compiler.fn.expr", "compiler.fn.exprInto", "compiler.fn.exprNew",
					"compiler.compiler.walk",
					"json.reviver.internalize", "json.writer.pollOutput":
					directAccounted[used(fobj)] = true
				}
			}
		}
	}

	// Build 1-hop accounted helper set: functions whose body directly calls a directAccounted symbol.
	oneHopAccounted := maps.Clone(directAccounted)
	accounted := map[*types.Func]bool{}
	if execFastObj != nil {
		accounted[execFastObj] = true
	}
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !strings.HasPrefix(p.path, modulePath) {
			continue
		}
		for _, file := range p.files {
			if p.isValidationFile(file) {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				fobj, ok := p.info.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				fobj = fobj.Origin()
				hasDirect := false
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if hasDirect {
						return false
					}
					if _, isLit := n.(*ast.FuncLit); isLit {
						return false
					}
					if call, ok := n.(*ast.CallExpr); ok && isDirectCall(p, call, directAccounted) {
						hasDirect = true
						return false
					}
					return true
				})
				if hasDirect {
					oneHopAccounted[fobj] = true
					accounted[fobj] = true
				}
			}
		}
	}

	// Propagate oneHopAccounted through unconditional single-call wrapper functions
	// (such as lockedRuns -> lockedRunsStep).
	for wrapperChanged := true; wrapperChanged; {
		wrapperChanged = false
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil || len(fn.Body.List) != 1 || isDebugOrValidateFunc(p, file, fn) {
						continue
					}
					fobj, ok := p.info.Defs[fn.Name].(*types.Func)
					if !ok {
						continue
					}
					fobj = fobj.Origin()
					if oneHopAccounted[fobj] {
						continue
					}
					var call *ast.CallExpr
					switch stmt := fn.Body.List[0].(type) {
					case *ast.ExprStmt:
						call, _ = ast.Unparen(stmt.X).(*ast.CallExpr)
					case *ast.ReturnStmt:
						if len(stmt.Results) == 1 {
							call, _ = ast.Unparen(stmt.Results[0]).(*ast.CallExpr)
						}
					}
					if call != nil && isDirectCall(p, call, oneHopAccounted) {
						oneHopAccounted[fobj] = true
						accounted[fobj] = true
						wrapperChanged = true
					}
				}
			}
		}
	}

	// Mark functions calling any 1-hop accounted helper (including inside closures such as lockedRuns)
	// and collect intra-package callers of unexported helpers.
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !strings.HasPrefix(p.path, modulePath) {
			continue
		}
		unexported := map[*types.Func]bool{}
		for _, file := range p.files {
			if p.isValidationFile(file) {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				fobj, ok := p.info.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				fobj = fobj.Origin()
				if !fobj.Exported() {
					unexported[fobj] = true
				}
			}
		}

		callers := map[*types.Func][]*types.Func{}
		escaped := map[*types.Func]bool{}
		for _, file := range p.files {
			if p.isValidationFile(file) {
				continue
			}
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
								if id, ok := n.(*ast.Ident); ok {
									if f, ok := used(p.info.Uses[id]).(*types.Func); ok && unexported[f] {
										escaped[f] = true
									}
								}
								return true
							})
						}
					}
				case *ast.FuncDecl:
					if d.Body == nil || isDebugOrValidateFunc(p, file, d) {
						continue
					}
					callerObj, ok := p.info.Defs[d.Name].(*types.Func)
					if !ok {
						continue
					}
					callerObj = callerObj.Origin()
					callFunIdents := map[*ast.Ident]bool{}
					ast.Inspect(d.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						if isDirectCall(p, call, oneHopAccounted) {
							accounted[callerObj] = true
						}
						if id := calleeIdent(call.Fun); id != nil {
							callFunIdents[id] = true
							if callee, ok := used(p.info.Uses[id]).(*types.Func); ok && unexported[callee] {
								if !slices.Contains(callers[callee], callerObj) {
									callers[callee] = append(callers[callee], callerObj)
								}
							}
						}
						return true
					})
					ast.Inspect(d.Body, func(n ast.Node) bool {
						if id, ok := n.(*ast.Ident); ok && !callFunIdents[id] {
							if f, ok := used(p.info.Uses[id]).(*types.Func); ok && unexported[f] {
								escaped[f] = true
							}
						}
						return true
					})
				}
			}
		}

		// Propagate accounting to unexported helpers whose intra-package callers are all accounted.
		changed := true
		for changed {
			changed = false
			for fn := range unexported {
				if accounted[fn] || escaped[fn] || len(callers[fn]) == 0 {
					continue
				}
				allAccounted := true
				for _, c := range callers[fn] {
					if !accounted[c] {
						allAccounted = false
						break
					}
				}
				if allAccounted {
					accounted[fn] = true
					changed = true
				}
			}
		}
	}

	return &chunkAccountingChecker{accounted: accounted}
}

func (c *chunkAccountingChecker) isAccounted(fobj *types.Func) bool {
	if c == nil || fobj == nil {
		return false
	}
	return c.accounted[fobj.Origin()]
}

// TestRuntimeLoopPolling enforces default-deny loop polling across JS-input-facing runtime
// packages. Every ForStmt and RangeStmt must either call a recognized polling function/method
// (or 1-hop polling helper), have a provably bounded iteration count in AST/types, or carry a
// statement-level //ekuma:bounded-loop or //ekuma:bounded-chunk directive directly above the loop.
func TestRuntimeLoopPolling(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		var dirs *directiveIndex
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !isLoopPollingTargetPkg(p.path) {
				continue
			}
			if dirs == nil {
				dirs = newDirectiveIndex(p.fset)
			}
			for _, file := range p.files {
				dirs.addFile(file)
			}
		}
		if dirs == nil {
			return
		}
		chunkAcc := newChunkAccountingChecker(t, prog)
		checkRuntimeLoopPolling(t, prog, dirs, chunkAcc, true)
		dirs.reportErrors(t, dirBoundedLoop)
	})
}

// corePollFuncNames lists the engine/heap functions trusted as direct polling primitives
// in TestRuntimeLoopPolling. Every entry is verified by TestCorePollFuncsVerified.
var corePollFuncNames = []string{
	"agent.Poll",
	"agent.PollAt",
	"agent.PollStep",
	"Poller.Poll",
	"PollerPollAtIndex",
	"ExecutionContext.proxyEnter",
	"agent.pushFrame",
	"ExecutionContext.RunJobs",
	"generator.resume",
}

// corePollStackBoundedEntries lists the small, audited set of stack-depth-bounded entry points
// permitted in corePollFuncNames without directly calling Poller.Poll / agent.Poll / pacer.Step*.
var corePollStackBoundedEntries = map[string]string{
	"agent.pushFrame":             "enforces call-stack depth bound and polls on frame entry",
	"generator.resume":            "enforces generator resume stack-depth bound and polls on resume",
	"ExecutionContext.proxyEnter": "enforces proxy recursion depth bound and polls on trap entry",
	"ExecutionContext.RunJobs":    "drains microtask queue with per-job polling",
}

// TestCorePollFuncsVerified ensures every entry in corePollFuncNames either is a root polling
// primitive, directly invokes Poller.Poll / agent.Poll / pacer.Step*, or belongs to the small
// documented corePollStackBoundedEntries set, preventing unpolled dispatch helpers from entering.
func TestCorePollFuncsVerified(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		directPollTargets := map[types.Object]bool{}
		for _, name := range []string{
			"agent.Poll",
			"Poller.Poll",
			"Poller.pollOutOfLine",
		} {
			for _, obj := range prog.function(t, name) {
				directPollTargets[used(obj)] = true
			}
		}
		for _, fn := range pollPacerMethods(t, prog) {
			directPollTargets[used(fn)] = true
		}
		for _, p := range prog.pkgs {
			if p.path != modulePath+"/internal/poll" {
				continue
			}
			for _, ifaceName := range []string{"Poller", "Mode"} {
				if tn, ok := p.pkg.Scope().Lookup(ifaceName).(*types.TypeName); ok {
					if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
						for m := range iface.Methods() {
							if m.Name() == "Poll" {
								directPollTargets[used(m)] = true
							}
						}
					}
				}
			}
			for _, fnName := range []string{"Step", "Steps"} {
				if fn, ok := p.pkg.Scope().Lookup(fnName).(*types.Func); ok {
					directPollTargets[used(fn)] = true
				}
			}
			break
		}

		decls := map[types.Object]struct {
			pkg *checkedPackage
			fn  *ast.FuncDecl
		}{}
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					if fobj, ok := p.info.Defs[fn.Name].(*types.Func); ok {
						decls[used(fobj)] = struct {
							pkg *checkedPackage
							fn  *ast.FuncDecl
						}{
							pkg: p,
							fn:  fn,
						}
					}
				}
			}
		}

		seenStackBounded := map[string]bool{}
		for _, name := range corePollFuncNames {
			if name == "agent.Poll" || name == "Poller.Poll" {
				continue
			}
			if _, ok := corePollStackBoundedEntries[name]; ok {
				seenStackBounded[name] = true
				continue
			}
			objs := prog.function(t, name)
			if len(objs) == 0 {
				t.Errorf("corePollFuncNames entry %q not found", name)
				continue
			}
			for _, obj := range objs {
				d, ok := decls[used(obj)]
				if !ok {
					t.Errorf("corePollFuncNames entry %q has no function body", name)
					continue
				}
				callsPoll := false
				ast.Inspect(d.fn.Body, func(n ast.Node) bool {
					if callsPoll {
						return false
					}
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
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
					if id != nil && directPollTargets[used(d.pkg.info.Uses[id])] {
						callsPoll = true
						return false
					}
					return true
				})
				if !callsPoll {
					t.Errorf("corePollFuncNames entry %q does not directly call Poller.Poll, agent.Poll, or pacer.Step* and is not in corePollStackBoundedEntries", name)
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(corePollStackBoundedEntries)) {
			if !seenStackBounded[name] {
				t.Errorf("corePollStackBoundedEntries entry %q is not in corePollFuncNames", name)
			}
		}
	})
}

func checkRuntimeLoopPolling(t *testing.T, prog *program, dirs *directiveIndex, chunkAcc *chunkAccountingChecker, report bool) {
	t.Helper()

	// Core polling functions and methods.
	corePollFuncs := map[types.Object]bool{}
	for _, name := range corePollFuncNames {
		for _, obj := range prog.function(t, name) {
			corePollFuncs[used(obj)] = true
		}
	}
	for _, fn := range pollPacerMethods(t, prog) {
		corePollFuncs[used(fn)] = true
	}
	for _, p := range prog.pkgs {
		if p.path != modulePath+"/internal/poll" {
			continue
		}
		for _, ifaceName := range []string{"Poller", "Mode"} {
			if tn, ok := p.pkg.Scope().Lookup(ifaceName).(*types.TypeName); ok {
				if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
					for m := range iface.Methods() {
						if m.Name() == "Poll" {
							corePollFuncs[used(m)] = true
						}
					}
				}
			}
		}
		if fn, ok := p.pkg.Scope().Lookup("Step").(*types.Func); ok {
			corePollFuncs[used(fn)] = true
		}
		if tn, ok := p.pkg.Scope().Lookup("Func").(*types.TypeName); ok {
			if named, ok := tn.Type().(*types.Named); ok {
				for m := range named.Methods() {
					if m.Name() == "Poll" {
						corePollFuncs[used(m)] = true
					}
				}
			}
		}
		break
	}

	calleeIdent := func(expr ast.Expr) *ast.Ident {
		switch fun := ast.Unparen(expr).(type) {
		case *ast.Ident:
			return fun
		case *ast.SelectorExpr:
			return fun.Sel
		case *ast.IndexExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		case *ast.IndexListExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		}
		return nil
	}

	isDirectPollCall := func(p *checkedPackage, call *ast.CallExpr, pollSet map[types.Object]bool) bool {
		id := calleeIdent(call.Fun)
		if id == nil {
			return false
		}
		obj := used(p.info.Uses[id])
		if pollSet[obj] {
			return true
		}
		// Calling a func() parameter, variable, or field named poll counts as polling.
		if v, ok := obj.(*types.Var); ok && v.Name() == "poll" {
			if sig, ok := v.Type().Underlying().(*types.Signature); ok && sig.Params().Len() == 0 && sig.Results().Len() == 0 {
				return true
			}
		}
		return false
	}

	// Register package-local step/enter pollers into corePollFuncs.
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !strings.HasPrefix(p.path, modulePath) {
			continue
		}
		for _, file := range p.files {
			if p.isValidationFile(file) {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				fobj, ok := p.info.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				if packageLocalPollStepNames[shortOwner(p, fn)] {
					corePollFuncs[used(fobj)] = true
				}
				switch shortOwner(p, fn) {
				case "parser.parser.next", "parser.parser.eat",
					"compiler.fn.expr", "compiler.fn.exprInto", "compiler.fn.exprNew",
					"compiler.compiler.walk",
					"json.reviver.internalize", "json.writer.pollOutput":
					corePollFuncs[used(fobj)] = true
				}
			}
		}
	}

	// Build 1-hop polling helper set: functions whose body directly calls a core poller.
	pollFuncs := maps.Clone(corePollFuncs)
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !strings.HasPrefix(p.path, modulePath) {
			continue
		}
		for _, file := range p.files {
			if p.isValidationFile(file) {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				fobj, ok := p.info.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				hasCorePoll := false
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if hasCorePoll {
						return false
					}
					if _, isLit := n.(*ast.FuncLit); isLit {
						return false
					}
					if call, ok := n.(*ast.CallExpr); ok && isDirectPollCall(p, call, corePollFuncs) {
						hasCorePoll = true
						return false
					}
					return true
				})
				if hasCorePoll {
					pollFuncs[used(fobj)] = true
				}
			}
		}
	}

	constIntVal := func(p *checkedPackage, expr ast.Expr) (int64, bool) {
		if expr == nil {
			return 0, false
		}
		tv, ok := p.info.Types[expr]
		if !ok || tv.Value == nil || tv.Value.Kind() != constant.Int {
			return 0, false
		}
		return constant.Int64Val(tv.Value)
	}

	fixedArrayBound := func(p *checkedPackage, expr ast.Expr) (int64, bool) {
		if expr == nil {
			return 0, false
		}
		t := p.info.TypeOf(expr)
		if t == nil {
			return 0, false
		}
		t = types.Unalias(t)
		if ptr, ok := t.(*types.Pointer); ok {
			t = types.Unalias(ptr.Elem())
		}
		if arr, ok := t.(*types.Array); ok {
			return arr.Len(), true
		}
		// Constant string literal (e.g. for _, c := range "abc")
		if tv, ok := p.info.Types[expr]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
			return int64(len(constant.StringVal(tv.Value))), true
		}
		return 0, false
	}

	isSmallConstExpr := func(p *checkedPackage, expr ast.Expr, limit int64) bool {
		if v, ok := constIntVal(p, expr); ok && v >= 0 && v <= limit {
			return true
		}
		// len(fixedArray)
		if call, ok := ast.Unparen(expr).(*ast.CallExpr); ok && len(call.Args) == 1 {
			if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
				if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "len" {
					if n, ok := fixedArrayBound(p, call.Args[0]); ok && n <= limit {
						return true
					}
				}
			}
		}
		return false
	}

	// Checks whether expr is bounded by <= limit (either constant, len(fixedArray), or min(..., <= limit)).
	var isBoundedBy func(p *checkedPackage, expr ast.Expr, limit int64, blockVars map[*types.Var]ast.Expr, depth int) bool
	isBoundedBy = func(p *checkedPackage, expr ast.Expr, limit int64, blockVars map[*types.Var]ast.Expr, depth int) bool {
		if expr == nil || depth > 4 {
			return false
		}
		expr = ast.Unparen(expr)
		if isSmallConstExpr(p, expr, limit) {
			return true
		}
		if id, ok := expr.(*ast.Ident); ok {
			if v, ok := p.info.Uses[id].(*types.Var); ok && blockVars[v] != nil {
				return isBoundedBy(p, blockVars[v], limit, blockVars, depth+1)
			}
			return false
		}
		if call, ok := expr.(*ast.CallExpr); ok {
			if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
				if bi, ok := p.info.Uses[id].(*types.Builtin); ok {
					switch bi.Name() {
					case "min":
						for _, arg := range call.Args {
							if isBoundedBy(p, arg, limit, blockVars, depth+1) {
								return true
							}
						}
					case "len":
						if len(call.Args) == 1 {
							if n, ok := fixedArrayBound(p, call.Args[0]); ok && n <= limit {
								return true
							}
						}
					}
				}
			}
		}
		return false
	}

	// Checks whether expr is base + K (or min(base + K, ...)) where K <= limit.
	isOffsetBounded := func(p *checkedPackage, base ast.Expr, bound ast.Expr, limit int64, blockVars map[*types.Var]ast.Expr) bool {
		baseID, baseIsID := ast.Unparen(base).(*ast.Ident)
		var baseVar *types.Var
		if baseIsID {
			baseVar, _ = p.info.Uses[baseID].(*types.Var)
		}
		var check func(e ast.Expr, depth int) bool
		check = func(e ast.Expr, depth int) bool {
			if e == nil || depth > 4 {
				return false
			}
			e = ast.Unparen(e)
			if id, ok := e.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok && blockVars[v] != nil {
					return check(blockVars[v], depth+1)
				}
				return false
			}
			if call, ok := e.(*ast.CallExpr); ok {
				if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
					if bi, ok := p.info.Uses[id].(*types.Builtin); ok && bi.Name() == "min" {
						for _, arg := range call.Args {
							if check(arg, depth+1) {
								return true
							}
						}
					}
				}
				return false
			}
			if bin, ok := e.(*ast.BinaryExpr); ok && bin.Op == token.ADD {
				// base + delta or delta + base
				matchesBase := func(side ast.Expr) bool {
					if baseVar == nil {
						return false
					}
					if sid, ok := ast.Unparen(side).(*ast.Ident); ok {
						return p.info.Uses[sid] == baseVar
					}
					return false
				}
				if matchesBase(bin.X) && isBoundedBy(p, bin.Y, limit, blockVars, 0) {
					return true
				}
				if matchesBase(bin.Y) && isBoundedBy(p, bin.X, limit, blockVars, 0) {
					return true
				}
			}
			return false
		}
		return check(bound, 0)
	}

	// Checks whether expr is a slice expression s[lo:hi] bounded to <= maxChunk in the same block.
	isChunkReslice := func(p *checkedPackage, sliceExpr *ast.SliceExpr, blockVars map[*types.Var]ast.Expr) bool {
		const maxChunk = int64(value.PollChunk)
		if sliceExpr.High == nil {
			return false
		}
		if sliceExpr.Low == nil {
			if isBoundedBy(p, sliceExpr.High, maxChunk, blockVars, 0) {
				return true
			}
		} else if isOffsetBounded(p, sliceExpr.Low, sliceExpr.High, maxChunk, blockVars) {
			return true
		}
		if hi, ok := constIntVal(p, sliceExpr.High); ok && hi <= maxChunk {
			return true
		}
		return false
	}

	isChunkSliceExpr := func(p *checkedPackage, expr ast.Expr, blockVars map[*types.Var]ast.Expr) bool {
		expr = ast.Unparen(expr)
		if se, ok := expr.(*ast.SliceExpr); ok && isChunkReslice(p, se, blockVars) {
			return true
		}
		if id, ok := expr.(*ast.Ident); ok {
			if v, ok := p.info.Uses[id].(*types.Var); ok && blockVars[v] != nil {
				if se, ok := ast.Unparen(blockVars[v]).(*ast.SliceExpr); ok && isChunkReslice(p, se, blockVars) {
					return true
				}
			}
		}
		return false
	}

	// Flatten top-level && conjuncts in a condition expression.
	var conjuncts func(e ast.Expr) []ast.Expr
	conjuncts = func(e ast.Expr) []ast.Expr {
		e = ast.Unparen(e)
		if bin, ok := e.(*ast.BinaryExpr); ok && bin.Op == token.LAND {
			return append(conjuncts(bin.X), conjuncts(bin.Y)...)
		}
		return []ast.Expr{e}
	}

	// mutatedVars collects variables mutated or having their address taken within root.
	mutatedVars := func(p *checkedPackage, root ast.Node) map[*types.Var]bool {
		if root == nil {
			return nil
		}
		var mutated map[*types.Var]bool
		mark := func(v *types.Var) {
			if v == nil {
				return
			}
			if mutated == nil {
				mutated = map[*types.Var]bool{}
			}
			mutated[v] = true
		}
		markIdent := func(expr ast.Expr) {
			if id, ok := ast.Unparen(expr).(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok {
					mark(v)
				}
			}
		}
		ast.Inspect(root, func(n ast.Node) bool {
			switch s := n.(type) {
			case *ast.AssignStmt:
				for _, lhs := range s.Lhs {
					markIdent(lhs)
				}
			case *ast.IncDecStmt:
				markIdent(s.X)
			case *ast.RangeStmt:
				if s.Tok == token.ASSIGN {
					markIdent(s.Key)
					markIdent(s.Value)
				}
			case *ast.UnaryExpr:
				if s.Op == token.AND {
					markIdent(s.X)
				}
			}
			return true
		})
		return mutated
	}

	exprMentionsAnyVar := func(p *checkedPackage, expr ast.Expr, vars map[*types.Var]bool) bool {
		if expr == nil || len(vars) == 0 {
			return false
		}
		found := false
		ast.Inspect(expr, func(n ast.Node) bool {
			if found {
				return false
			}
			if id, ok := n.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok && vars[v] {
					found = true
					return false
				}
			}
			return true
		})
		return found
	}

	// isLogOrUTF8BackstepLoop recognizes loops that are provably O(log N) (halving/doubling,
	// bit-clearing, binary search) or UTF-8 continuation-byte back-steps (<= 3 bytes).
	isLogOrUTF8BackstepLoop := func(p *checkedPackage, l *ast.ForStmt) bool {
		// Check UTF-8 continuation-byte backstep: condition checks !utf8.RuneStart(...) or & 0xc0 == 0x80.
		if l.Cond != nil {
			hasUTF8Cont := false
			ast.Inspect(l.Cond, func(n ast.Node) bool {
				if hasUTF8Cont {
					return false
				}
				switch e := n.(type) {
				case *ast.CallExpr:
					if sel, ok := ast.Unparen(e.Fun).(*ast.SelectorExpr); ok {
						if fn, ok := used(p.info.Uses[sel.Sel]).(*types.Func); ok && fn.Pkg() != nil && fn.Pkg().Path() == "unicode/utf8" && fn.Name() == "RuneStart" {
							hasUTF8Cont = true
							return false
						}
					}
				case *ast.BinaryExpr:
					if e.Op == token.EQL {
						checkMask := func(a, b ast.Expr) bool {
							bv, ok := constIntVal(p, b)
							if !ok || bv != 0x80 {
								return false
							}
							andBin, ok := ast.Unparen(a).(*ast.BinaryExpr)
							if !ok || andBin.Op != token.AND {
								return false
							}
							if mv, ok := constIntVal(p, andBin.Y); ok && mv == 0xc0 {
								return true
							}
							if mv, ok := constIntVal(p, andBin.X); ok && mv == 0xc0 {
								return true
							}
							return false
						}
						if checkMask(e.X, e.Y) || checkMask(e.Y, e.X) {
							hasUTF8Cont = true
							return false
						}
					}
				}
				return true
			})
			if hasUTF8Cont {
				return true
			}
		}

		// Check multiplicative/shift/bit-clearing progression in Post or top-level Body statements.
		isLogAssign := func(s ast.Stmt) bool {
			as, ok := s.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
				return false
			}
			switch as.Tok {
			case token.SHR_ASSIGN, token.SHL_ASSIGN:
				if v, ok := constIntVal(p, as.Rhs[0]); ok && v >= 1 {
					return true
				}
			case token.QUO_ASSIGN, token.MUL_ASSIGN:
				if v, ok := constIntVal(p, as.Rhs[0]); ok && v >= 2 {
					return true
				}
			case token.AND_ASSIGN:
				// mask &= mask - 1
				if lhsID, ok := ast.Unparen(as.Lhs[0]).(*ast.Ident); ok {
					if lv, ok := p.info.Uses[lhsID].(*types.Var); ok {
						if bin, ok := ast.Unparen(as.Rhs[0]).(*ast.BinaryExpr); ok && bin.Op == token.SUB {
							if xid, ok := ast.Unparen(bin.X).(*ast.Ident); ok && p.info.Uses[xid] == lv {
								if v, ok := constIntVal(p, bin.Y); ok && v == 1 {
									return true
								}
							}
						}
					}
				}
			case token.ASSIGN:
				lhsID, ok := ast.Unparen(as.Lhs[0]).(*ast.Ident)
				if !ok {
					return false
				}
				lv, ok := p.info.Uses[lhsID].(*types.Var)
				if !ok {
					return false
				}
				bin, ok := ast.Unparen(as.Rhs[0]).(*ast.BinaryExpr)
				if !ok {
					return false
				}
				if xid, ok := ast.Unparen(bin.X).(*ast.Ident); ok && p.info.Uses[xid] == lv {
					switch bin.Op {
					case token.SHR, token.SHL:
						if v, ok := constIntVal(p, bin.Y); ok && v >= 1 {
							return true
						}
					case token.QUO, token.MUL:
						if v, ok := constIntVal(p, bin.Y); ok && v >= 2 {
							return true
						}
					}
				}
			}
			return false
		}
		if l.Post != nil && isLogAssign(l.Post) {
			return true
		}
		if l.Body != nil {
			if slices.ContainsFunc(l.Body.List, isLogAssign) {
				return true
			}
		}

		// Check binary search: for lo < hi { mid := ... >> 1 or / 2; if ... { lo = mid + 1 } else { hi = mid } }
		if l.Cond != nil && l.Body != nil && len(l.Body.List) >= 2 {
			if condBin, ok := ast.Unparen(l.Cond).(*ast.BinaryExpr); ok && (condBin.Op == token.LSS || condBin.Op == token.LEQ) {
				loID, ok1 := ast.Unparen(condBin.X).(*ast.Ident)
				hiID, ok2 := ast.Unparen(condBin.Y).(*ast.Ident)
				if ok1 && ok2 {
					loVar, _ := p.info.Uses[loID].(*types.Var)
					hiVar, _ := p.info.Uses[hiID].(*types.Var)
					if loVar != nil && hiVar != nil {
						var midVar *types.Var
						if first, ok := l.Body.List[0].(*ast.AssignStmt); ok && len(first.Lhs) == 1 && len(first.Rhs) == 1 {
							if midID, ok := ast.Unparen(first.Lhs[0]).(*ast.Ident); ok {
								if def, ok := p.info.Defs[midID].(*types.Var); ok {
									midVar = def
								}
								if midVar != nil {
									hasMidHalving := false
									ast.Inspect(first.Rhs[0], func(n ast.Node) bool {
										if bin, ok := n.(*ast.BinaryExpr); ok {
											if (bin.Op == token.SHR && func() bool { v, ok := constIntVal(p, bin.Y); return ok && v == 1 }()) ||
												(bin.Op == token.QUO && func() bool { v, ok := constIntVal(p, bin.Y); return ok && v == 2 }()) {
												hasMidHalving = true
												return false
											}
										}
										return true
									})
									if hasMidHalving {
										updatesLo, updatesHi := false, false
										ast.Inspect(l.Body, func(n ast.Node) bool {
											if as, ok := n.(*ast.AssignStmt); ok && as.Tok == token.ASSIGN && len(as.Lhs) == 1 {
												if id, ok := ast.Unparen(as.Lhs[0]).(*ast.Ident); ok {
													if p.info.Uses[id] == loVar {
														updatesLo = true
													}
													if p.info.Uses[id] == hiVar {
														updatesHi = true
													}
												}
											}
											return true
										})
										if updatesLo && updatesHi {
											return true
										}
									}
								}
							}
						}
					}
				}
			}
		}
		return false
	}

	isProvablyBoundedLoop := func(p *checkedPackage, loop ast.Node, blockVars map[*types.Var]ast.Expr, roTables map[*types.Var]int64, varBounds map[*types.Var]int64, rangePairs map[*types.Var]*types.Var, chunkVars map[*types.Var]bool) bool {
		const maxIter = int64(poll.Interval)
		isVarOrExprBounded := func(expr ast.Expr) bool {
			expr = ast.Unparen(expr)
			if isBoundedSpanType(p.info.TypeOf(expr)) {
				return true
			}
			if n, ok := compositeLitLen(p, expr); ok && n <= maxIter {
				return true
			}
			if id, ok := expr.(*ast.Ident); ok {
				if v, ok := p.info.Uses[id].(*types.Var); ok {
					if chunkVars[v] {
						return true
					}
					if n, ok := roTables[v]; ok && n <= maxIter {
						return true
					}
					if b, ok := varBounds[v]; ok && b <= maxIter {
						return true
					}
				}
			}
			return false
		}
		switch l := loop.(type) {
		case *ast.RangeStmt:
			if isVarOrExprBounded(l.X) {
				return true
			}
			if n, ok := fixedArrayBound(p, l.X); ok && n <= maxIter {
				return true
			}
			if isBoundedBy(p, l.X, maxIter, blockVars, 0) {
				return true
			}
			if isChunkSliceExpr(p, l.X, blockVars) {
				return true
			}
			// range s[start:end] where (start, end) came from poll.Ranges
			if se, ok := ast.Unparen(l.X).(*ast.SliceExpr); ok && se.Low != nil && se.High != nil {
				if loID, ok := ast.Unparen(se.Low).(*ast.Ident); ok {
					if hiID, ok := ast.Unparen(se.High).(*ast.Ident); ok {
						loV, _ := p.info.Uses[loID].(*types.Var)
						hiV, _ := p.info.Uses[hiID].(*types.Var)
						if loV != nil && hiV != nil && rangePairs[loV] == hiV {
							return true
						}
					}
				}
			}
			return false
		case *ast.ForStmt:
			if isLogOrUTF8BackstepLoop(p, l) {
				return true
			}
			// Recognize while-style chunked scan loops: for i < end && ... { i++ }
			// where end = i + min(K, ...) or (i, end) is offset-bounded, and i strictly advances.
			if l.Init == nil && l.Post == nil && l.Cond != nil && l.Body != nil {
				for _, conj := range conjuncts(l.Cond) {
					condBin, ok := ast.Unparen(conj).(*ast.BinaryExpr)
					if !ok {
						continue
					}
					lhsID, ok := ast.Unparen(condBin.X).(*ast.Ident)
					if !ok {
						continue
					}
					lv, ok := p.info.Uses[lhsID].(*types.Var)
					if !ok {
						continue
					}
					// Check that the last top-level statement of Body is lv++ or lv-- (or lv += const).
					if len(l.Body.List) == 0 {
						continue
					}
					lastStmt := l.Body.List[len(l.Body.List)-1]
					incBody, decBody := false, false
					switch st := lastStmt.(type) {
					case *ast.IncDecStmt:
						if pid, ok := ast.Unparen(st.X).(*ast.Ident); ok && p.info.Uses[pid] == lv {
							incBody = st.Tok == token.INC
							decBody = st.Tok == token.DEC
						}
					case *ast.AssignStmt:
						if len(st.Lhs) == 1 && len(st.Rhs) == 1 {
							if pid, ok := ast.Unparen(st.Lhs[0]).(*ast.Ident); ok && p.info.Uses[pid] == lv {
								if step, ok := constIntVal(p, st.Rhs[0]); ok && step > 0 {
									incBody = st.Tok == token.ADD_ASSIGN
									decBody = st.Tok == token.SUB_ASSIGN
								}
							}
						}
					}
					if (condBin.Op == token.LSS || condBin.Op == token.LEQ) && incBody {
						if isOffsetBounded(p, condBin.X, condBin.Y, maxIter, blockVars) || isBoundedBy(p, condBin.Y, maxIter, blockVars, 0) {
							return true
						}
					}
					if (condBin.Op == token.GTR || condBin.Op == token.GEQ) && decBody {
						if isOffsetBounded(p, condBin.Y, condBin.X, maxIter, blockVars) {
							return true
						}
					}
				}
			}
			if l.Init == nil || l.Cond == nil || l.Post == nil {
				return false
			}
			initAssign, ok := l.Init.(*ast.AssignStmt)
			if !ok || (initAssign.Tok != token.DEFINE && initAssign.Tok != token.ASSIGN) || len(initAssign.Lhs) != 1 || len(initAssign.Rhs) != 1 {
				return false
			}
			initID, ok := ast.Unparen(initAssign.Lhs[0]).(*ast.Ident)
			if !ok {
				return false
			}
			var loopVar *types.Var
			if def, ok := p.info.Defs[initID].(*types.Var); ok {
				loopVar = def
			} else if use, ok := p.info.Uses[initID].(*types.Var); ok {
				loopVar = use
			}
			if loopVar == nil {
				return false
			}
			bodyMutated := mutatedVars(p, l.Body)
			if bodyMutated[loopVar] {
				return false
			}
			postMutated := mutatedVars(p, l.Post)
			delete(postMutated, loopVar)

			initVal, initIsConst := constIntVal(p, initAssign.Rhs[0])

			incOK := false
			decOK := false
			switch post := l.Post.(type) {
			case *ast.IncDecStmt:
				if pid, ok := ast.Unparen(post.X).(*ast.Ident); ok && p.info.Uses[pid] == loopVar {
					incOK = post.Tok == token.INC
					decOK = post.Tok == token.DEC
				}
			case *ast.AssignStmt:
				if len(post.Lhs) == 1 && len(post.Rhs) == 1 {
					if pid, ok := ast.Unparen(post.Lhs[0]).(*ast.Ident); ok && p.info.Uses[pid] == loopVar {
						if step, ok := constIntVal(p, post.Rhs[0]); ok && step > 0 {
							incOK = post.Tok == token.ADD_ASSIGN
							decOK = post.Tok == token.SUB_ASSIGN
						}
					}
				}
			}

			for _, conj := range conjuncts(l.Cond) {
				condBin, ok := ast.Unparen(conj).(*ast.BinaryExpr)
				if !ok {
					continue
				}
				lhsID, ok := ast.Unparen(condBin.X).(*ast.Ident)
				if !ok || p.info.Uses[lhsID] != loopVar {
					continue
				}
				if exprMentionsAnyVar(p, condBin.Y, bodyMutated) || exprMentionsAnyVar(p, condBin.Y, postMutated) {
					continue
				}
				switch condBin.Op {
				case token.LSS, token.LEQ:
					if !incOK {
						continue
					}
					// for i := start; i < end; i++ where (start, end) came from poll.Ranges
					if loID, ok := ast.Unparen(initAssign.Rhs[0]).(*ast.Ident); ok {
						if hiID, ok := ast.Unparen(condBin.Y).(*ast.Ident); ok {
							loV, _ := p.info.Uses[loID].(*types.Var)
							hiV, _ := p.info.Uses[hiID].(*types.Var)
							if loV != nil && hiV != nil && rangePairs[loV] == hiV {
								return true
							}
						}
					}
					if initIsConst {
						if bound, ok := constIntVal(p, condBin.Y); ok {
							span := bound - initVal
							if condBin.Op == token.LEQ {
								span++
							}
							if span >= 0 && span <= maxIter {
								return true
							}
						}
						if initVal >= 0 && isBoundedBy(p, condBin.Y, maxIter, blockVars, 0) {
							return true
						}
						if initVal >= 0 && isVarOrExprBounded(condBin.Y) {
							return true
						}
						if initVal >= 0 {
							if call, ok := ast.Unparen(condBin.Y).(*ast.CallExpr); ok && len(call.Args) == 1 {
								if cid, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
									if bi, ok := p.info.Uses[cid].(*types.Builtin); ok && bi.Name() == "len" {
										if isChunkSliceExpr(p, call.Args[0], blockVars) || isVarOrExprBounded(call.Args[0]) {
											return true
										}
									}
								}
							}
						}
					}
					// for i := base; i < end; i++ where end = min(base+K, ...)
					if isOffsetBounded(p, initAssign.Rhs[0], condBin.Y, maxIter, blockVars) {
						return true
					}
				case token.GTR, token.GEQ:
					if !decOK {
						continue
					}
					if initIsConst {
						if bound, ok := constIntVal(p, condBin.Y); ok {
							span := initVal - bound
							if condBin.Op == token.GEQ {
								span++
							}
							if span >= 0 && span <= maxIter {
								return true
							}
						}
					}
					// for i := len(small)-1; i >= 0; i--
					if bound, ok := constIntVal(p, condBin.Y); ok && bound >= 0 {
						if bin, ok := ast.Unparen(initAssign.Rhs[0]).(*ast.BinaryExpr); ok && bin.Op == token.SUB {
							if call, ok := ast.Unparen(bin.X).(*ast.CallExpr); ok && len(call.Args) == 1 {
								if cid, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
									if bi, ok := p.info.Uses[cid].(*types.Builtin); ok && bi.Name() == "len" && isVarOrExprBounded(call.Args[0]) {
										return true
									}
								}
							}
						}
					}
				}
			}
		}
		return false
	}

	loopPolls := func(p *checkedPackage, loop ast.Node, pollClosures map[*types.Var]bool) bool {
		var roots []ast.Node
		switch l := loop.(type) {
		case *ast.ForStmt:
			roots = []ast.Node{l.Cond, l.Post, l.Body}
		case *ast.RangeStmt:
			roots = []ast.Node{l.X, l.Body}
		}
		polled := false
		for _, root := range roots {
			if root == nil || polled {
				continue
			}
			ast.Inspect(root, func(n ast.Node) bool {
				if polled {
					return false
				}
				if n != root {
					switch n.(type) {
					case *ast.FuncLit, *ast.ForStmt, *ast.RangeStmt:
						return false
					}
				}
				if call, ok := n.(*ast.CallExpr); ok {
					if isDirectPollCall(p, call, pollFuncs) {
						polled = true
						return false
					}
					if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
						if v, ok := p.info.Uses[id].(*types.Var); ok && pollClosures[v] {
							polled = true
							return false
						}
					}
				}
				return true
			})
		}
		return polled
	}

	var unpolledCount int

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isLoopPollingTargetPkg(p.path) {
			continue
		}
		roTables := collectReadOnlyPkgTables(p)
		onceOnly := collectOnceOnlyFuncs(p)
		for _, file := range p.files {
			if p.isValidationFile(file) || strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				if fn.Name.Name == "init" {
					continue
				}
				fobj, _ := p.info.Defs[fn.Name].(*types.Func)
				if fobj != nil && onceOnly[fobj] {
					continue
				}
				owner := shortOwner(p, fn)

				// Collect local closure variables whose FuncLit body calls a poller.
				pollClosures := map[*types.Var]bool{}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					as, ok := n.(*ast.AssignStmt)
					if !ok || len(as.Lhs) != len(as.Rhs) {
						return true
					}
					for j, rhs := range as.Rhs {
						lit, ok := ast.Unparen(rhs).(*ast.FuncLit)
						if !ok || lit.Body == nil {
							continue
						}
						callsPoll := false
						ast.Inspect(lit.Body, func(cn ast.Node) bool {
							if callsPoll {
								return false
							}
							if call, ok := cn.(*ast.CallExpr); ok && isDirectPollCall(p, call, pollFuncs) {
								callsPoll = true
								return false
							}
							return true
						})
						if callsPoll {
							if id, ok := ast.Unparen(as.Lhs[j]).(*ast.Ident); ok {
								if v, ok := p.info.Defs[id].(*types.Var); ok {
									pollClosures[v] = true
								} else if v, ok := p.info.Uses[id].(*types.Var); ok {
									pollClosures[v] = true
								}
							}
						}
					}
					return true
				})

				extractBounds := func(cond ast.Expr, positive bool, varBounds map[*types.Var]int64) {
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
							default:
								continue
							}
						}
						extractTarget := func(e ast.Expr) *types.Var {
							e = ast.Unparen(e)
							if id, ok := e.(*ast.Ident); ok {
								v, _ := p.info.Uses[id].(*types.Var)
								return v
							}
							if call, ok := e.(*ast.CallExpr); ok && len(call.Args) == 1 {
								if cid, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
									if bi, ok := p.info.Uses[cid].(*types.Builtin); ok && (bi.Name() == "len" || bi.Name() == "cap") {
										if aid, ok := ast.Unparen(call.Args[0]).(*ast.Ident); ok {
											v, _ := p.info.Uses[aid].(*types.Var)
											return v
										}
									}
								}
							}
							return nil
						}
						var target *types.Var
						var bound int64
						var hasBound bool
						switch op {
						case token.LSS, token.LEQ:
							target = extractTarget(bin.X)
							if v, ok := constIntVal(p, bin.Y); ok && v >= 0 {
								bound = v
								if op == token.LSS && bound > 0 {
									bound--
								}
								hasBound = true
							}
						case token.GTR, token.GEQ:
							target = extractTarget(bin.Y)
							if v, ok := constIntVal(p, bin.X); ok && v >= 0 {
								bound = v
								if op == token.GTR && bound > 0 {
									bound--
								}
								hasBound = true
							}
						}
						if target != nil && hasBound {
							if prev, exists := varBounds[target]; !exists || bound < prev {
								varBounds[target] = bound
							}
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

				var walkBlock func(stmts []ast.Stmt, parentVars map[*types.Var]ast.Expr, parentBounds map[*types.Var]int64, parentRanges map[*types.Var]*types.Var, parentChunks map[*types.Var]bool, labelLine int)
				walkFuncLits := func(root ast.Node) {
					if root == nil {
						return
					}
					ast.Inspect(root, func(n ast.Node) bool {
						if call, ok := n.(*ast.CallExpr); ok && isSyncOnceCall(p, call) {
							return false
						}
						if lit, ok := n.(*ast.FuncLit); ok && lit.Body != nil {
							walkBlock(lit.Body.List, nil, nil, nil, nil, 0)
							return false
						}
						return true
					})
				}
				invalidate := func(blockVars map[*types.Var]ast.Expr, varBounds map[*types.Var]int64, root ast.Node) {
					for v := range mutatedVars(p, root) {
						delete(blockVars, v)
						delete(varBounds, v)
					}
				}
				consumeLoopDirective := func(loop ast.Node, lblLine int) bool {
					if dirs.consumeNode(file, dirBoundedLoop, loop) {
						return true
					}
					if lblLine > 0 && dirs.consumeLine(file, dirBoundedLoop, lblLine) {
						return true
					}
					if dirs.consumeNode(file, dirBoundedChunk, loop) || (lblLine > 0 && dirs.consumeLine(file, dirBoundedChunk, lblLine)) {
						if report && chunkAcc != nil && !chunkAcc.isAccounted(fobj) {
							t.Errorf("%s: %s uses //ekuma:bounded-chunk without polling or cumulative work charging", p.fset.Position(loop.Pos()).String(), owner)
						}
						return true
					}
					return false
				}
				walkBlock = func(stmts []ast.Stmt, parentVars map[*types.Var]ast.Expr, parentBounds map[*types.Var]int64, parentRanges map[*types.Var]*types.Var, parentChunks map[*types.Var]bool, labelLine int) {
					blockVars := maps.Clone(parentVars)
					if blockVars == nil {
						blockVars = map[*types.Var]ast.Expr{}
					}
					varBounds := maps.Clone(parentBounds)
					if varBounds == nil {
						varBounds = map[*types.Var]int64{}
					}
					rangePairs := maps.Clone(parentRanges)
					if rangePairs == nil {
						rangePairs = map[*types.Var]*types.Var{}
					}
					chunkVars := maps.Clone(parentChunks)
					if chunkVars == nil {
						chunkVars = map[*types.Var]bool{}
					}
					for _, stmt := range stmts {
						lbl := labelLine
						labelLine = 0
						if as, ok := stmt.(*ast.AssignStmt); ok {
							for _, rhs := range as.Rhs {
								walkFuncLits(rhs)
								invalidate(blockVars, varBounds, rhs)
							}
							if (as.Tok == token.DEFINE || as.Tok == token.ASSIGN) && len(as.Lhs) == len(as.Rhs) {
								for j, lhs := range as.Lhs {
									if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
										var v *types.Var
										if def, ok := p.info.Defs[id].(*types.Var); ok {
											v = def
										} else if use, ok := p.info.Uses[id].(*types.Var); ok {
											v = use
										}
										if v != nil {
											if exprMentionsAnyVar(p, as.Rhs[j], map[*types.Var]bool{v: true}) {
												delete(blockVars, v)
												delete(varBounds, v)
											} else {
												blockVars[v] = as.Rhs[j]
												delete(varBounds, v)
											}
										}
									}
								}
							} else {
								invalidate(blockVars, varBounds, as)
							}
							continue
						}
						switch s := stmt.(type) {
						case *ast.ForStmt:
							walkFuncLits(s.Init)
							walkFuncLits(s.Cond)
							walkFuncLits(s.Post)
							if !loopPolls(p, s, pollClosures) && !isProvablyBoundedLoop(p, s, blockVars, roTables, varBounds, rangePairs, chunkVars) {
								if !consumeLoopDirective(s, lbl) && report {
									unpolledCount++
									t.Errorf("%s: %s has unpolled for loop", p.fset.Position(s.Pos()).String(), owner)
								}
							}
							walkBlock(s.Body.List, blockVars, varBounds, rangePairs, chunkVars, 0)
							invalidate(blockVars, varBounds, s)
						case *ast.RangeStmt:
							walkFuncLits(s.X)
							if !loopPolls(p, s, pollClosures) && !isProvablyBoundedLoop(p, s, blockVars, roTables, varBounds, rangePairs, chunkVars) {
								if !consumeLoopDirective(s, lbl) && report {
									unpolledCount++
									t.Errorf("%s: %s has unpolled range loop", p.fset.Position(s.Pos()).String(), owner)
								}
							}
							bodyRanges := maps.Clone(rangePairs)
							bodyChunks := maps.Clone(chunkVars)
							if call, ok := ast.Unparen(s.X).(*ast.CallExpr); ok {
								if cid := calleeIdent(call.Fun); cid != nil {
									if fobj, ok := used(p.info.Uses[cid]).(*types.Func); ok && fobj.Pkg() != nil {
										if fobj.Pkg().Path() == modulePath+"/internal/poll" && fobj.Name() == "Ranges" && len(call.Args) == 3 {
											if isBoundedBy(p, call.Args[2], int64(poll.Chunk), blockVars, 0) {
												var kVar, vVar *types.Var
												if kid, ok := ast.Unparen(s.Key).(*ast.Ident); ok {
													if def, ok := p.info.Defs[kid].(*types.Var); ok {
														kVar = def
													} else if use, ok := p.info.Uses[kid].(*types.Var); ok {
														kVar = use
													}
												}
												if vid, ok := ast.Unparen(s.Value).(*ast.Ident); ok {
													if def, ok := p.info.Defs[vid].(*types.Var); ok {
														vVar = def
													} else if use, ok := p.info.Uses[vid].(*types.Var); ok {
														vVar = use
													}
												}
												if kVar != nil && vVar != nil {
													bodyRanges[kVar] = vVar
												}
											}
										} else if fobj.Pkg().Path() == modulePath+"/internal/wtf8" && fobj.Name() == "Chunks" && len(call.Args) == 3 {
											if isBoundedBy(p, call.Args[2], int64(poll.Chunk), blockVars, 0) {
												if kid, ok := ast.Unparen(s.Key).(*ast.Ident); ok {
													var kVar *types.Var
													if def, ok := p.info.Defs[kid].(*types.Var); ok {
														kVar = def
													} else if use, ok := p.info.Uses[kid].(*types.Var); ok {
														kVar = use
													}
													if kVar != nil {
														bodyChunks[kVar] = true
													}
												}
											}
										}
									}
								}
							}
							walkBlock(s.Body.List, blockVars, varBounds, bodyRanges, bodyChunks, 0)
							invalidate(blockVars, varBounds, s)
						case *ast.BlockStmt:
							walkBlock(s.List, blockVars, varBounds, rangePairs, chunkVars, 0)
							invalidate(blockVars, varBounds, s)
						case *ast.IfStmt:
							walkFuncLits(s.Init)
							walkFuncLits(s.Cond)
							ifVars := maps.Clone(blockVars)
							ifBounds := maps.Clone(varBounds)
							if s.Init != nil {
								invalidate(ifVars, ifBounds, s.Init)
							}
							thenBounds := maps.Clone(ifBounds)
							extractBounds(s.Cond, true, thenBounds)
							walkBlock(s.Body.List, ifVars, thenBounds, rangePairs, chunkVars, 0)
							if s.Else != nil {
								elseBounds := maps.Clone(ifBounds)
								extractBounds(s.Cond, false, elseBounds)
								walkBlock([]ast.Stmt{s.Else}, ifVars, elseBounds, rangePairs, chunkVars, 0)
							}
							if bodyExits(s.Body) {
								extractBounds(s.Cond, false, varBounds)
							}
							invalidate(blockVars, varBounds, s)
						case *ast.SwitchStmt:
							walkFuncLits(s.Init)
							walkFuncLits(s.Tag)
							walkBlock(s.Body.List, blockVars, varBounds, rangePairs, chunkVars, 0)
							invalidate(blockVars, varBounds, s)
						case *ast.TypeSwitchStmt:
							walkFuncLits(s.Init)
							walkFuncLits(s.Assign)
							walkBlock(s.Body.List, blockVars, varBounds, rangePairs, chunkVars, 0)
							invalidate(blockVars, varBounds, s)
						case *ast.CaseClause:
							for _, expr := range s.List {
								walkFuncLits(expr)
							}
							walkBlock(s.Body, blockVars, varBounds, rangePairs, chunkVars, 0)
							invalidate(blockVars, varBounds, s)
						case *ast.SelectStmt:
							walkBlock(s.Body.List, blockVars, varBounds, rangePairs, chunkVars, 0)
							invalidate(blockVars, varBounds, s)
						case *ast.CommClause:
							walkFuncLits(s.Comm)
							walkBlock(s.Body, blockVars, varBounds, rangePairs, chunkVars, 0)
							invalidate(blockVars, varBounds, s)
						case *ast.LabeledStmt:
							walkBlock([]ast.Stmt{s.Stmt}, blockVars, varBounds, rangePairs, chunkVars, p.fset.Position(s.Pos()).Line)
							invalidate(blockVars, varBounds, s)
						default:
							walkFuncLits(stmt)
							invalidate(blockVars, varBounds, stmt)
						}
					}
				}
				walkBlock(fn.Body.List, nil, nil, nil, nil, 0)
			}
		}
	}
	if report && unpolledCount > 0 {
		t.Logf("total unpolled loops flagged: %d", unpolledCount)
	}
}

// pollingAPINamingAllowlist lists non-test polling lifecycle helpers whose names legitimately
// end in Poll or Polled. Operations must use their default name for the polled version and
// reserve the Unpolled suffix for statically poll-free context-free API paths.
var pollingAPINamingAllowlist = map[string]string{
	"runtime/engine.ExecutionContext.canPoll":     "polling lifecycle predicate",
	"runtime/engine.ExecutionContext.parsePoll":   "polling lifecycle helper",
	"runtime/engine.ExecutionContext.runningPoll": "polling lifecycle helper",
	"runtime/engine.Host.EnterPoll":               "polling lifecycle entry",
	"runtime/engine.Host.LeavePoll":               "polling lifecycle exit",
	"intl/number.callPoll":                        "nil-safe poller invocation helper",
	"numconv.callPoll":                            "nil-safe poller invocation helper",
	"runtime/internal/heap.Poller.recordPoll":     "polling instrumentation helper",
}

// TestPollingAPINaming enforces that non-test functions and methods do not add *Poll or *Polled
// variants of operations. Polled behavior belongs on the default name, while statically poll-free
// variants for context-free host APIs use the Unpolled suffix.
func TestPollingAPINaming(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		usedAllow := map[string]bool{}
		for _, p := range prog.pkgs {
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				filename := p.fset.Position(file.Pos()).Filename
				if p.isValidationFile(file) || strings.HasSuffix(filename, "_test.go") {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok {
						continue
					}
					name := fn.Name.Name
					if name == "Poll" {
						continue
					}
					if !strings.HasSuffix(name, "Poll") && !strings.HasSuffix(name, "Polled") {
						continue
					}
					owner := shortOwner(&p, fn)
					if pollingAPINamingAllowlist[owner] != "" {
						usedAllow[owner] = true
					} else {
						t.Errorf("%v: %s uses forbidden *Poll/*Polled suffix; make the default name polled and use *Unpolled only for context-free APIs", p.fset.Position(fn.Pos()), owner)
					}
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(pollingAPINamingAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no pollingAPINamingAllowlist entry", name)
			}
		}
	})
}

// unpolledCallerAllowlist lists non-test functions outside root ekuma and builtin initialization
// that may call *Unpolled helpers (context-free API paths, fixed-constant keys, or error formatting).
var unpolledCallerAllowlist = map[string]string{
	"runtime/internal/heap.RealmFlushPendingGlobals":       "materializes fixed built-in global names",
	"runtime/internal/heap.RealmAppendCanonicalGlobalKeys": "materializes fixed built-in global names",
	"runtime/engine.ExecutionContext.initRealmGlobals":     "realm initialization defines fixed String.prototype.length property",
	"runtime/engine.ExecutionContext.FillBuiltinGlobal":    "builtin initialization with fixed name",
	"runtime/engine.ExecutionContext.FillBinaryGlobal":     "builtin initialization with fixed name",
	"runtime/engine.ExecutionContext.NewFunction":          "context-free host API function creation",
	"builtin.initThrowTypeError":                           "builtin initialization freezes %ThrowTypeError% with fixed empty name",
	"builtin.method":                                       "builtin initialization helper with constant name",
	"builtin.methodWithState":                              "builtin initialization helper with constant name",
	"builtin.constant":                                     "builtin initialization helper with constant name",
	"builtin.temporalConstructor":                          "builtin initialization helper with constant name",
	"builtin/intl.InitStringLocale":                        "builtin initialization with constant name",
	"builtin/intl.constructor":                             "builtin initialization helper with constant name",
	"builtin/intl.method":                                  "builtin initialization helper with constant name",
}

// TestUnpolledCallerBoundary verifies that *Unpolled helpers are called only from other *Unpolled
// functions, context-free API paths, builtin initialization, or explicitly allowlisted helpers.
func TestUnpolledCallerBoundary(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		usedAllow := map[string]bool{}
		isBuiltinInitPkg := func(path string) bool {
			return path == modulePath+"/internal/builtin" || path == modulePath+"/internal/builtin/intl"
		}
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			if !strings.HasPrefix(p.path, modulePath) {
				continue
			}
			for _, file := range p.files {
				if p.isValidationFile(file) {
					continue
				}
				for _, decl := range file.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
						continue
					}
					if strings.HasSuffix(fn.Name.Name, "Unpolled") {
						continue
					}
					owner := shortOwner(p, fn)
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						var id *ast.Ident
						switch fun := ast.Unparen(call.Fun).(type) {
						case *ast.Ident:
							id = fun
						case *ast.SelectorExpr:
							id = fun.Sel
						}
						if id == nil {
							return true
						}
						callee, ok := used(p.info.Uses[id]).(*types.Func)
						if !ok || callee.Pkg() == nil || !strings.HasPrefix(callee.Pkg().Path(), modulePath) {
							return true
						}
						if !strings.HasSuffix(callee.Name(), "Unpolled") {
							return true
						}
						if p.path == modulePath {
							return true
						}
						// Builtin initialization may intern or share constant literal names via *Unpolled helpers.
						if isBuiltinInitPkg(p.path) && (callee.Name() == "InternUnpolled" || callee.Name() == "SharedStringUnpolled") && len(call.Args) == 1 {
							if tv, ok := p.info.Types[call.Args[0]]; ok && tv.Value != nil {
								return true
							}
							// Also allow small helper wrappers in builtin/builtin.go and builtin/intl/intl.go
							// that only receive constant literal names from init* functions.
							if strings.HasPrefix(fn.Name.Name, "init") || fn.Name.Name == "addMethod" || fn.Name.Name == "addMethodN" || fn.Name.Name == "addConst" || fn.Name.Name == "defineCtor" || fn.Name.Name == "defineAccessor" || fn.Name.Name == "defineMethod" || fn.Name.Name == "getter" || fn.Name.Name == "functionKindConstructor" {
								return true
							}
						}
						if unpolledCallerAllowlist[owner] != "" {
							usedAllow[owner] = true
						} else {
							t.Errorf("%v: %s calls %s outside context-free API or builtin initialization", p.fset.Position(call.Pos()), owner, callee.Name())
						}
						return true
					})
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(unpolledCallerAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no unpolledCallerAllowlist entry", name)
			}
		}
	})
}

// TestPollingThresholds checks that polling offsets fit on narrow targets.
func TestPollingThresholds(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		for i := range prog.pkgs {
			p := &prog.pkgs[i]
			for _, file := range p.files {
				ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
					switch n := n.(type) {
					case *ast.Ident:
						if n.Name == "nextPoll" {
							if _, ok := p.info.Defs[n].(*types.Var); ok {
								t.Errorf("%v: use poll.Pacer or poll.Ranges instead of nextPoll", p.fset.Position(n.Pos()))
							}
						}
					case *ast.BinaryExpr:
						if n.Op == token.ADD {
							checkPollAddition(t, p, n.X, n.Y, stack)
							checkPollAddition(t, p, n.Y, n.X, stack)
						}
					case *ast.AssignStmt:
						if n.Tok == token.ADD_ASSIGN {
							checkPollAddition(t, p, n.Lhs[0], n.Rhs[0], stack)
						}
					}
					return true
				})
			}
		}
	})
}

func pollOffset(p *checkedPackage, e ast.Expr) bool {
	v := p.info.Types[e].Value
	if v == nil || v.Kind() != constant.Int || constant.Compare(v, token.LSS, constant.MakeInt64(1<<14)) {
		return false
	}
	e = ast.Unparen(e)
	if call, ok := e.(*ast.CallExpr); ok && p.info.Types[call.Fun].IsType() {
		return pollOffset(p, call.Args[0])
	}
	if sel, ok := e.(*ast.SelectorExpr); ok {
		e = sel.Sel
	}
	id, ok := e.(*ast.Ident)
	if !ok {
		return false
	}
	c, ok := p.info.Uses[id].(*types.Const)
	if !ok || c.Pkg() == nil || c.Pkg().Path() != modulePath && !strings.HasPrefix(c.Pkg().Path(), modulePath+"/") {
		return false
	}
	name := strings.ToLower(c.Name())
	return strings.Contains(name, "poll") || strings.Contains(name, "chunk") ||
		strings.HasSuffix(name, "step") || strings.HasSuffix(name, "interval")
}

func checkPollAddition(t *testing.T, p *checkedPackage, x, step ast.Expr, stack []ast.Node) {
	if !pollOffset(p, step) || p.info.Types[x].Value != nil {
		return
	}
	typ, ok := p.info.TypeOf(x).Underlying().(*types.Basic)
	if !ok {
		return
	}
	switch typ.Kind() {
	case types.Int, types.Int32, types.Uint, types.Uint32:
	default:
		return
	}
ancestors:
	for _, parent := range slices.Backward(stack) {
		var cond ast.Expr
		switch n := parent.(type) {
		case *ast.BinaryExpr:
			if n.Op == token.LAND && n.Y.Pos() <= x.Pos() {
				cond = n.X
			}
		case *ast.IfStmt:
			if n.Body.Pos() <= x.Pos() && x.End() <= n.Body.End() {
				cond = n.Cond
			}
		case *ast.ForStmt:
			if n.Body.Pos() <= x.Pos() || n.Post != nil && n.Post.Pos() <= x.Pos() {
				cond = n.Cond
			}
		case *ast.FuncLit:
			break ancestors
		}
		if cond != nil && boundsPollAddition(p, cond, x, step) {
			return
		}
	}
	t.Errorf("%v: %s addition of %s may wrap; use poll.Pacer, poll.Ranges, a subtraction bound or 64-bit arithmetic",
		p.fset.Position(x.Pos()), typ, types.ExprString(step))
}

func boundsPollAddition(p *checkedPackage, cond, x, step ast.Expr) bool {
	b, ok := ast.Unparen(cond).(*ast.BinaryExpr)
	if !ok {
		return false
	}
	if b.Op == token.LAND {
		return boundsPollAddition(p, b.X, x, step) || boundsPollAddition(p, b.Y, x, step)
	}
	if b.Op != token.GTR && b.Op != token.GEQ {
		return false
	}
	diff, ok := ast.Unparen(b.X).(*ast.BinaryExpr)
	if !ok || diff.Op != token.SUB || !samePollIndex(p, diff.Y, x) {
		return false
	}
	limit := p.info.Types[b.Y].Value
	return limit != nil && constant.Compare(limit, token.GEQ, p.info.Types[step].Value)
}

func samePollIndex(p *checkedPackage, a, b ast.Expr) bool {
	switch a := ast.Unparen(a).(type) {
	case *ast.Ident:
		id, ok := ast.Unparen(b).(*ast.Ident)
		return ok && p.info.Uses[a] == p.info.Uses[id]
	case *ast.SelectorExpr:
		sel, ok := ast.Unparen(b).(*ast.SelectorExpr)
		return ok && a.Sel.Name == sel.Sel.Name && samePollIndex(p, a.X, sel.X)
	}
	return false
}

// unflushedPacerAllowlist lists non-test functions that declare a local poll.Pacer whose
// accumulated steps are intentionally not flushed on exit. Keep this list minimal and justified.
var unflushedPacerAllowlist = map[string]string{}

type localPacerViolation struct {
	owner     string
	pacerName string
	pos       token.Position
}

// TestLocalPacerFlushed checks that every local poll.Pacer variable in non-test runtime and
// polling-target packages is flushed on every non-panicking/non-throwing exit path after it is
// stepped (via explicit pacer.Flush(...) / poll.Flush(&pacer, ...) or a defer that flushes it).
// Note: in functions that can throw JS exceptions (cx.Throw*) or invoke user JS, prefer explicit
// Flush calls on normal return paths rather than defer, because defer runs during panic unwinding
// and a poll InterruptSignal inside defer could mask or alter the active exception.
func TestLocalPacerFlushed(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		violations := checkLocalPacerFlushed(t, prog)
		usedAllow := map[string]bool{}
		for _, v := range violations {
			if unflushedPacerAllowlist[v.owner] != "" {
				usedAllow[v.owner] = true
				continue
			}
			t.Errorf("%v: %s exits without flushing local poll.Pacer %q", v.pos, v.owner, v.pacerName)
		}
		for _, name := range slices.Sorted(maps.Keys(unflushedPacerAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no unflushedPacerAllowlist entry", name)
			}
		}
	})
}

func checkLocalPacerFlushed(t *testing.T, prog *program) []localPacerViolation {
	t.Helper()

	var pacerTypeObj types.Object
	var pacerFlushMethod *types.Func
	var pollFlushFunc *types.Func
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if p.path != modulePath+"/internal/poll" {
			continue
		}
		if tn, ok := p.pkg.Scope().Lookup("Pacer").(*types.TypeName); ok {
			pacerTypeObj = tn
			if named, ok := tn.Type().(*types.Named); ok {
				for m := range named.Methods() {
					if m.Name() == "Flush" {
						pacerFlushMethod = m.Origin()
					}
				}
			}
		}
		if fn, ok := p.pkg.Scope().Lookup("Flush").(*types.Func); ok {
			pollFlushFunc = fn.Origin()
		}
		break
	}
	if pacerTypeObj == nil || pacerFlushMethod == nil || pollFlushFunc == nil {
		t.Fatal("poll.Pacer, (*poll.Pacer).Flush, or poll.Flush not found")
	}

	isPacerType := func(typ types.Type) bool {
		if typ == nil {
			return false
		}
		named, ok := types.Unalias(typ).(*types.Named)
		return ok && named.Obj() == pacerTypeObj
	}

	calleeIdent := func(expr ast.Expr) *ast.Ident {
		switch fun := ast.Unparen(expr).(type) {
		case *ast.Ident:
			return fun
		case *ast.SelectorExpr:
			return fun.Sel
		case *ast.IndexExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		case *ast.IndexListExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		}
		return nil
	}

	isTerminatingExprStmt := func(stmt ast.Stmt) bool {
		es, ok := stmt.(*ast.ExprStmt)
		if !ok {
			return false
		}
		call, ok := ast.Unparen(es.X).(*ast.CallExpr)
		if !ok {
			return false
		}
		switch fun := ast.Unparen(call.Fun).(type) {
		case *ast.Ident:
			return fun.Name == "panic"
		case *ast.SelectorExpr:
			return strings.HasPrefix(fun.Sel.Name, "Throw")
		}
		return false
	}

	type pacerState struct {
		reachable bool
		dirty     bool
		deferred  bool
	}
	joinState := func(a, b pacerState) pacerState {
		if !a.reachable {
			return b
		}
		if !b.reachable {
			return a
		}
		return pacerState{
			reachable: true,
			dirty:     a.dirty || b.dirty,
			deferred:  a.deferred && b.deferred,
		}
	}

	type localPacerDecl struct {
		v         *types.Var
		declBlock *ast.BlockStmt
		declIdx   int
		inLoop    bool
	}

	var violations []localPacerViolation

	checkFuncBody := func(p *checkedPackage, owner string, body *ast.BlockStmt) {
		// Collect local poll.Pacer declarations owned by this function (not inside nested FuncLits).
		var decls []localPacerDecl
		var collectDecls func(block *ast.BlockStmt, inLoop bool)
		collectDecls = func(block *ast.BlockStmt, inLoop bool) {
			if block == nil {
				return
			}
			var walkStmt func(stmt ast.Stmt, idx int, parentBlock *ast.BlockStmt, loop bool)
			walkStmt = func(stmt ast.Stmt, idx int, parentBlock *ast.BlockStmt, loop bool) {
				if stmt == nil {
					return
				}
				switch s := stmt.(type) {
				case *ast.DeclStmt:
					gd, ok := s.Decl.(*ast.GenDecl)
					if !ok || gd.Tok != token.VAR {
						return
					}
					for _, spec := range gd.Specs {
						vs, ok := spec.(*ast.ValueSpec)
						if !ok {
							continue
						}
						for _, name := range vs.Names {
							if v, ok := p.info.Defs[name].(*types.Var); ok && isPacerType(v.Type()) {
								decls = append(decls, localPacerDecl{
									v:         v,
									declBlock: parentBlock,
									declIdx:   idx,
									inLoop:    loop,
								})
							}
						}
					}
				case *ast.AssignStmt:
					if s.Tok == token.DEFINE {
						for _, lhs := range s.Lhs {
							if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
								if v, ok := p.info.Defs[id].(*types.Var); ok && isPacerType(v.Type()) {
									decls = append(decls, localPacerDecl{
										v:         v,
										declBlock: parentBlock,
										declIdx:   idx,
										inLoop:    loop,
									})
								}
							}
						}
					}
				case *ast.BlockStmt:
					collectDecls(s, loop)
				case *ast.IfStmt:
					collectDecls(s.Body, loop)
					if s.Else != nil {
						walkStmt(s.Else, -1, nil, loop)
					}
				case *ast.ForStmt:
					collectDecls(s.Body, true)
				case *ast.RangeStmt:
					collectDecls(s.Body, true)
				case *ast.SwitchStmt:
					for _, cc := range s.Body.List {
						if clause, ok := cc.(*ast.CaseClause); ok {
							for i, cs := range clause.Body {
								walkStmt(cs, i, &ast.BlockStmt{Lbrace: clause.Colon, List: clause.Body, Rbrace: clause.End()}, loop)
							}
						}
					}
				case *ast.TypeSwitchStmt:
					for _, cc := range s.Body.List {
						if clause, ok := cc.(*ast.CaseClause); ok {
							for i, cs := range clause.Body {
								walkStmt(cs, i, &ast.BlockStmt{Lbrace: clause.Colon, List: clause.Body, Rbrace: clause.End()}, loop)
							}
						}
					}
				case *ast.SelectStmt:
					for _, cc := range s.Body.List {
						if clause, ok := cc.(*ast.CommClause); ok {
							for i, cs := range clause.Body {
								walkStmt(cs, i, &ast.BlockStmt{Lbrace: clause.Colon, List: clause.Body, Rbrace: clause.End()}, loop)
							}
						}
					}
				case *ast.LabeledStmt:
					walkStmt(s.Stmt, idx, parentBlock, loop)
				}
			}
			for i, stmt := range block.List {
				walkStmt(stmt, i, block, inLoop)
			}
		}
		collectDecls(body, false)

		for _, decl := range decls {
			v := decl.v
			isPacerIdent := func(expr ast.Expr) bool {
				id, ok := ast.Unparen(expr).(*ast.Ident)
				return ok && p.info.Uses[id] == v
			}
			isAddrOfPacer := func(expr ast.Expr) bool {
				u, ok := ast.Unparen(expr).(*ast.UnaryExpr)
				return ok && u.Op == token.AND && isPacerIdent(u.X)
			}
			isFlushCall := func(call *ast.CallExpr) bool {
				if call == nil {
					return false
				}
				if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
					if fn, ok := used(p.info.Uses[sel.Sel]).(*types.Func); ok && fn == pacerFlushMethod {
						if isPacerIdent(sel.X) || isAddrOfPacer(sel.X) {
							return true
						}
					}
				}
				if id := calleeIdent(call.Fun); id != nil {
					if fn, ok := used(p.info.Uses[id]).(*types.Func); ok && fn == pollFlushFunc {
						if len(call.Args) >= 1 && isAddrOfPacer(call.Args[0]) {
							return true
						}
					}
				}
				return false
			}
			isDeferFlush := func(d *ast.DeferStmt) bool {
				if isFlushCall(d.Call) {
					return true
				}
				lit, ok := ast.Unparen(d.Call.Fun).(*ast.FuncLit)
				if !ok || lit.Body == nil {
					return false
				}
				for _, stmt := range lit.Body.List {
					if _, isRet := stmt.(*ast.ReturnStmt); isRet {
						return false
					}
					if es, ok := stmt.(*ast.ExprStmt); ok {
						if call, ok := ast.Unparen(es.X).(*ast.CallExpr); ok && isFlushCall(call) {
							return true
						}
					}
				}
				return false
			}

			evalNode := func(root ast.Node, st pacerState) pacerState {
				if root == nil || !st.reachable {
					return st
				}
				ast.Inspect(root, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && isFlushCall(call) {
						st.dirty = false
						return false
					}
					if id, ok := n.(*ast.Ident); ok && p.info.Uses[id] == v {
						st.dirty = true
					}
					return true
				})
				return st
			}

			type breakTarget struct {
				label   string
				isLoop  bool
				breakSt pacerState
				contSt  pacerState
			}

			var reportedPos token.Pos
			reportAt := func(pos token.Pos) {
				if reportedPos == token.NoPos {
					reportedPos = pos
				}
			}

			var targets []*breakTarget
			findTarget := func(label string, wantLoop bool) *breakTarget {
				for _, tgt := range slices.Backward(targets) {
					if label != "" {
						if tgt.label == label {
							return tgt
						}
					} else if !wantLoop || tgt.isLoop {
						return tgt
					}
				}
				return nil
			}

			var walkStmts func(stmts []ast.Stmt, st pacerState, pendingLabel string) pacerState
			walkStmts = func(stmts []ast.Stmt, st pacerState, pendingLabel string) pacerState {
				for _, stmt := range stmts {
					if !st.reachable {
						break
					}
					lbl := pendingLabel
					pendingLabel = ""
					switch s := stmt.(type) {
					case *ast.LabeledStmt:
						st = walkStmts([]ast.Stmt{s.Stmt}, st, s.Label.Name)
					case *ast.DeferStmt:
						if isDeferFlush(s) {
							st.deferred = true
						} else {
							st = evalNode(s.Call, st)
						}
					case *ast.ReturnStmt:
						for _, res := range s.Results {
							st = evalNode(res, st)
						}
						if st.dirty && !st.deferred {
							reportAt(s.Pos())
						}
						st.reachable = false
					case *ast.BranchStmt:
						switch s.Tok {
						case token.BREAK:
							label := ""
							if s.Label != nil {
								label = s.Label.Name
							}
							if tgt := findTarget(label, false); tgt != nil {
								tgt.breakSt = joinState(tgt.breakSt, st)
							} else if st.dirty && (!st.deferred || decl.inLoop) {
								reportAt(s.Pos())
							}
							st.reachable = false
						case token.CONTINUE:
							label := ""
							if s.Label != nil {
								label = s.Label.Name
							}
							if tgt := findTarget(label, true); tgt != nil {
								tgt.contSt = joinState(tgt.contSt, st)
							} else if st.dirty && (!st.deferred || decl.inLoop) {
								reportAt(s.Pos())
							}
							st.reachable = false
						case token.GOTO:
							if st.dirty && !st.deferred {
								reportAt(s.Pos())
							}
							st.reachable = false
						case token.FALLTHROUGH:
							// Handled by SwitchStmt.
						}
					case *ast.BlockStmt:
						st = walkStmts(s.List, st, "")
					case *ast.IfStmt:
						st = evalNode(s.Init, st)
						st = evalNode(s.Cond, st)
						thenSt := walkStmts(s.Body.List, st, "")
						var elseSt pacerState
						if s.Else != nil {
							elseSt = walkStmts([]ast.Stmt{s.Else}, st, "")
						} else {
							elseSt = st
						}
						st = joinState(thenSt, elseSt)
					case *ast.ForStmt:
						st = evalNode(s.Init, st)
						st = evalNode(s.Cond, st)
						infinite := s.Cond == nil
						inSt := st
						var exitSt pacerState
						if !infinite {
							exitSt = st
						}
						for range 3 {
							tgt := &breakTarget{label: lbl, isLoop: true}
							targets = append(targets, tgt)
							bodyOut := walkStmts(s.Body.List, inSt, "")
							targets = targets[:len(targets)-1]
							contSt := joinState(bodyOut, tgt.contSt)
							contSt = evalNode(s.Post, contSt)
							contSt = evalNode(s.Cond, contSt)
							exitSt = joinState(exitSt, tgt.breakSt)
							if !infinite {
								exitSt = joinState(exitSt, contSt)
							}
							nextIn := joinState(inSt, contSt)
							if nextIn == inSt {
								break
							}
							inSt = nextIn
						}
						st = exitSt
					case *ast.RangeStmt:
						st = evalNode(s.X, st)
						inSt := st
						exitSt := st
						for range 3 {
							tgt := &breakTarget{label: lbl, isLoop: true}
							targets = append(targets, tgt)
							bodyOut := walkStmts(s.Body.List, inSt, "")
							targets = targets[:len(targets)-1]
							contSt := joinState(bodyOut, tgt.contSt)
							exitSt = joinState(exitSt, tgt.breakSt)
							exitSt = joinState(exitSt, contSt)
							nextIn := joinState(inSt, contSt)
							if nextIn == inSt {
								break
							}
							inSt = nextIn
						}
						st = exitSt
					case *ast.SwitchStmt:
						st = evalNode(s.Init, st)
						st = evalNode(s.Tag, st)
						tgt := &breakTarget{label: lbl, isLoop: false}
						targets = append(targets, tgt)
						var exitSt pacerState
						hasDefault := false
						var fallSt pacerState
						for _, cc := range s.Body.List {
							clause, ok := cc.(*ast.CaseClause)
							if !ok {
								continue
							}
							caseIn := st
							for _, expr := range clause.List {
								caseIn = evalNode(expr, caseIn)
							}
							if len(clause.List) == 0 {
								hasDefault = true
							}
							caseIn = joinState(caseIn, fallSt)
							fallSt = pacerState{}
							hasFallthrough := len(clause.Body) > 0
							if hasFallthrough {
								br, ok := clause.Body[len(clause.Body)-1].(*ast.BranchStmt)
								hasFallthrough = ok && br.Tok == token.FALLTHROUGH
							}
							out := walkStmts(clause.Body, caseIn, "")
							if hasFallthrough {
								fallSt = out
							} else {
								exitSt = joinState(exitSt, out)
							}
						}
						targets = targets[:len(targets)-1]
						exitSt = joinState(exitSt, tgt.breakSt)
						if !hasDefault {
							exitSt = joinState(exitSt, st)
						}
						st = exitSt
					case *ast.TypeSwitchStmt:
						st = evalNode(s.Init, st)
						st = evalNode(s.Assign, st)
						tgt := &breakTarget{label: lbl, isLoop: false}
						targets = append(targets, tgt)
						var exitSt pacerState
						hasDefault := false
						for _, cc := range s.Body.List {
							clause, ok := cc.(*ast.CaseClause)
							if !ok {
								continue
							}
							if len(clause.List) == 0 {
								hasDefault = true
							}
							out := walkStmts(clause.Body, st, "")
							exitSt = joinState(exitSt, out)
						}
						targets = targets[:len(targets)-1]
						exitSt = joinState(exitSt, tgt.breakSt)
						if !hasDefault {
							exitSt = joinState(exitSt, st)
						}
						st = exitSt
					case *ast.SelectStmt:
						tgt := &breakTarget{label: lbl, isLoop: false}
						targets = append(targets, tgt)
						var exitSt pacerState
						for _, cc := range s.Body.List {
							clause, ok := cc.(*ast.CommClause)
							if !ok {
								continue
							}
							caseIn := evalNode(clause.Comm, st)
							out := walkStmts(clause.Body, caseIn, "")
							exitSt = joinState(exitSt, out)
						}
						targets = targets[:len(targets)-1]
						exitSt = joinState(exitSt, tgt.breakSt)
						st = exitSt
					default:
						st = evalNode(s, st)
						if isTerminatingExprStmt(s) {
							st.reachable = false
						}
					}
				}
				return st
			}

			out := walkStmts(decl.declBlock.List[decl.declIdx+1:], pacerState{reachable: true}, "")
			if out.reachable && out.dirty && (!out.deferred || decl.inLoop) {
				reportAt(decl.declBlock.Rbrace)
			}
			if reportedPos != token.NoPos {
				violations = append(violations, localPacerViolation{
					owner:     owner,
					pacerName: v.Name(),
					pos:       p.fset.Position(reportedPos),
				})
			}
		}
	}

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isLoopPollingTargetPkg(p.path) && p.path != modulePath+"/internal/poll" {
			continue
		}
		onceOnly := collectOnceOnlyFuncs(p)
		for _, file := range p.files {
			if p.isValidationFile(file) || strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				if fn.Name.Name == "init" {
					continue
				}
				fobj, _ := p.info.Defs[fn.Name].(*types.Func)
				if fobj != nil && onceOnly[fobj] {
					continue
				}
				owner := shortOwner(p, fn)
				checkFuncBody(p, owner, fn.Body)
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && isSyncOnceCall(p, call) {
						return false
					}
					if lit, ok := n.(*ast.FuncLit); ok && lit.Body != nil {
						checkFuncBody(p, owner, lit.Body)
					}
					return true
				})
			}
		}
	}
	return violations
}

// TestLocalPacerFlushedUnit verifies checkLocalPacerFlushed on synthetic functions covering
// explicit flush, defer flush, generic poll.Flush, early returns inside loops, loop-local pacers,
// and throwing exits.
func TestLocalPacerFlushedUnit(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	type srcPkg struct {
		path string
		src  string
	}
	sources := []srcPkg{
		{
			path: modulePath + "/internal/poll",
			src: `package poll
type Poller interface { Poll() }
type Mode interface { Poll(); isPollMode() }
type Pacer struct { steps int }
func (p *Pacer) Step(Poller) {}
func (p *Pacer) Flush(Poller) {}
func Step[P Mode](*Pacer, P) {}
func Flush[P Mode](*Pacer, P) {}
`,
		},
		{
			path: modulePath,
			src: `package ekuma
import "github.com/hajimehoshi/ekuma/internal/poll"
type ctx struct{}
func (*ctx) Poll() {}
func (*ctx) ThrowTypeError(string) {}
func stepHelper(p poll.Poller, pacer *poll.Pacer) { pacer.Step(p) }

func GoodExplicit(p poll.Poller, n int) int {
	var pacer poll.Pacer
	for i := range n {
		pacer.Step(p)
		if i == 5 {
			pacer.Flush(p)
			return i
		}
	}
	pacer.Flush(p)
	return n
}

func GoodDefer(p poll.Poller, n int) int {
	var pacer poll.Pacer
	defer pacer.Flush(p)
	for i := range n {
		pacer.Step(p)
		if i == 5 {
			return i
		}
	}
	return n
}

func GoodGeneric[P poll.Mode](p P, n int) {
	var pacer poll.Pacer
	for range n {
		poll.Step(&pacer, p)
	}
	poll.Flush(&pacer, p)
}

func GoodThrow(cx *ctx, n int) {
	var pacer poll.Pacer
	for i := range n {
		pacer.Step(cx)
		if i == 5 {
			cx.ThrowTypeError("boom")
		}
	}
	pacer.Flush(cx)
}

func BadFallthrough(p poll.Poller, n int) {
	var pacer poll.Pacer
	for range n {
		pacer.Step(p)
	}
}

func BadEarlyReturnAfterStep(p poll.Poller, n int) int {
	var pacer poll.Pacer
	for i := range n {
		pacer.Step(p)
		if i == 5 {
			return i
		}
	}
	pacer.Flush(p)
	return n
}

func BadEarlyReturnBeforeStep(p poll.Poller, n int) int {
	var pacer poll.Pacer
	for i := range n {
		if i == 5 {
			return i
		}
		pacer.Step(p)
	}
	pacer.Flush(p)
	return n
}

func BadHelperPass(p poll.Poller, n int) {
	var pacer poll.Pacer
	for range n {
		stepHelper(p, &pacer)
	}
}

func BadLoopLocal(p poll.Poller, n int) {
	for range n {
		var pacer poll.Pacer
		pacer.Step(p)
	}
}
`,
		},
	}

	imported := mapImporter{}
	var pkgs []checkedPackage
	for _, sp := range sources {
		f, err := parser.ParseFile(fset, sp.path+".go", sp.src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", sp.path, err)
		}
		info := &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Instances:  map[*ast.Ident]types.Instance{},
		}
		cfg := types.Config{
			Importer: imported,
		}
		pkg, err := cfg.Check(sp.path, fset, []*ast.File{f}, info)
		if err != nil {
			t.Fatalf("typecheck %s: %v", sp.path, err)
		}
		imported[sp.path] = pkg
		pkgs = append(pkgs, checkedPackage{
			path:  sp.path,
			fset:  fset,
			files: []*ast.File{f},
			pkg:   pkg,
			info:  *info,
		})
	}

	prog := &program{pkgs: pkgs}
	violations := checkLocalPacerFlushed(t, prog)
	got := map[string]bool{}
	for _, v := range violations {
		got[v.owner] = true
	}
	wantFail := []string{
		"ekuma.BadFallthrough",
		"ekuma.BadEarlyReturnAfterStep",
		"ekuma.BadEarlyReturnBeforeStep",
		"ekuma.BadHelperPass",
		"ekuma.BadLoopLocal",
	}
	for _, name := range wantFail {
		if !got[name] {
			t.Errorf("expected violation for %s, got none (violations: %+v)", name, violations)
		}
	}
	wantPass := []string{
		"ekuma.GoodExplicit",
		"ekuma.GoodDefer",
		"ekuma.GoodGeneric",
		"ekuma.GoodThrow",
	}
	for _, name := range wantPass {
		if got[name] {
			t.Errorf("unexpected violation for %s (violations: %+v)", name, violations)
		}
	}
}

// unflushedStructPacerAllowlist lists non-test functions that own a struct with a poll.Pacer
// field whose accumulated steps are intentionally not flushed on exit. Keep this list empty
// unless a long-lived/cross-call pacer has a documented justification.
var unflushedStructPacerAllowlist = map[string]string{}

type structPacerViolation struct {
	owner  string
	target string
	reason string
	pos    token.Position
}

// TestStructPacerFlushed checks that every struct field of type poll.Pacer in non-test runtime
// and polling-target packages is flushed on every normal exit path of the owning operation after
// being stepped, and is never overwritten (directly or by reassigning the owning struct) while
// holding unflushed steps.
func TestStructPacerFlushed(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		violations := checkStructPacerFlushed(t, prog)
		usedAllow := map[string]bool{}
		for _, v := range violations {
			if unflushedStructPacerAllowlist[v.owner] != "" {
				usedAllow[v.owner] = true
				continue
			}
			t.Errorf("%v: %s %s (%s)", v.pos, v.owner, v.reason, v.target)
		}
		for _, name := range slices.Sorted(maps.Keys(unflushedStructPacerAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no unflushedStructPacerAllowlist entry", name)
			}
		}
	})
}

func checkStructPacerFlushed(t *testing.T, prog *program) []structPacerViolation {
	t.Helper()

	var pacerTypeObj types.Object
	var pacerFlushMethod *types.Func
	var pollFlushFunc *types.Func
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if p.path != modulePath+"/internal/poll" {
			continue
		}
		if tn, ok := p.pkg.Scope().Lookup("Pacer").(*types.TypeName); ok {
			pacerTypeObj = tn
			if named, ok := tn.Type().(*types.Named); ok {
				for m := range named.Methods() {
					if m.Name() == "Flush" {
						pacerFlushMethod = m.Origin()
					}
				}
			}
		}
		if fn, ok := p.pkg.Scope().Lookup("Flush").(*types.Func); ok {
			pollFlushFunc = fn.Origin()
		}
		break
	}
	if pacerTypeObj == nil || pacerFlushMethod == nil || pollFlushFunc == nil {
		t.Fatal("poll.Pacer, (*poll.Pacer).Flush, or poll.Flush not found")
	}

	isPacerType := func(typ types.Type) bool {
		if typ == nil {
			return false
		}
		named, ok := types.Unalias(typ).(*types.Named)
		return ok && named.Obj() == pacerTypeObj
	}

	// unwrapStruct returns the named struct TypeName for T or *T, or nil.
	unwrapNamedStruct := func(typ types.Type) (*types.TypeName, *types.Struct) {
		if typ == nil {
			return nil, nil
		}
		if ptr, ok := types.Unalias(typ).(*types.Pointer); ok {
			typ = ptr.Elem()
		}
		named, ok := types.Unalias(typ).(*types.Named)
		if !ok {
			return nil, nil
		}
		st, ok := named.Underlying().(*types.Struct)
		if !ok {
			return nil, nil
		}
		return named.Obj(), st
	}

	// Collect all named struct types in checked packages that directly or transitively contain
	// a value field of type poll.Pacer.
	type pacerFieldPath struct {
		fields []*types.Var // chain of struct fields ending in poll.Pacer
		name   string       // dotted field path, e.g. "pace" or "stream.pace"
	}

	structPacers := map[*types.TypeName][]pacerFieldPath{}
	var collectPaths func(st *types.Struct, visiting map[*types.TypeName]bool) []pacerFieldPath
	collectPaths = func(st *types.Struct, visiting map[*types.TypeName]bool) []pacerFieldPath {
		var out []pacerFieldPath
		for f := range st.Fields() {
			if isPacerType(f.Type()) {
				out = append(out, pacerFieldPath{
					fields: []*types.Var{f},
					name:   f.Name(),
				})
				continue
			}
			// Only recurse into value struct fields (not pointers, which are borrowed).
			named, ok := types.Unalias(f.Type()).(*types.Named)
			if !ok || named.Obj() == pacerTypeObj {
				continue
			}
			subSt, ok := named.Underlying().(*types.Struct)
			if !ok || visiting[named.Obj()] {
				continue
			}
			visiting[named.Obj()] = true
			for _, sp := range collectPaths(subSt, visiting) {
				chain := make([]*types.Var, 0, 1+len(sp.fields))
				chain = append(chain, f)
				chain = append(chain, sp.fields...)
				out = append(out, pacerFieldPath{
					fields: chain,
					name:   f.Name() + "." + sp.name,
				})
			}
			delete(visiting, named.Obj())
		}
		return out
	}

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isLoopPollingTargetPkg(p.path) && p.path != modulePath+"/internal/poll" {
			continue
		}
		scope := p.pkg.Scope()
		for _, name := range scope.Names() {
			tn, ok := scope.Lookup(name).(*types.TypeName)
			if !ok || tn == pacerTypeObj {
				continue
			}
			st, ok := tn.Type().Underlying().(*types.Struct)
			if !ok {
				continue
			}
			if paths := collectPaths(st, map[*types.TypeName]bool{tn: true}); len(paths) > 0 {
				structPacers[tn] = paths
			}
		}
	}

	calleeIdent := func(expr ast.Expr) *ast.Ident {
		switch fun := ast.Unparen(expr).(type) {
		case *ast.Ident:
			return fun
		case *ast.SelectorExpr:
			return fun.Sel
		case *ast.IndexExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		case *ast.IndexListExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		}
		return nil
	}

	isTerminatingExprStmt := func(stmt ast.Stmt) bool {
		es, ok := stmt.(*ast.ExprStmt)
		if !ok {
			return false
		}
		call, ok := ast.Unparen(es.X).(*ast.CallExpr)
		if !ok {
			return false
		}
		switch fun := ast.Unparen(call.Fun).(type) {
		case *ast.Ident:
			return fun.Name == "panic"
		case *ast.SelectorExpr:
			return strings.HasPrefix(fun.Sel.Name, "Throw")
		}
		return false
	}

	// matchFieldChain checks if expr is baseVar.f0.f1... matching path.fields.
	matchFieldChain := func(p *checkedPackage, expr ast.Expr, baseVar *types.Var, fields []*types.Var) bool {
		cur := ast.Unparen(expr)
		for _, field := range slices.Backward(fields) {
			sel, ok := cur.(*ast.SelectorExpr)
			if !ok {
				return false
			}
			if p.info.Uses[sel.Sel] != field {
				return false
			}
			cur = ast.Unparen(sel.X)
		}
		id, ok := cur.(*ast.Ident)
		return ok && p.info.Uses[id] == baseVar
	}

	// isDirectPacerFlush checks if call is baseVar.<fields>.Flush(...) or poll.Flush(&baseVar.<fields>, ...).
	isDirectPacerFlush := func(p *checkedPackage, call *ast.CallExpr, baseVar *types.Var, fields []*types.Var) bool {
		if call == nil {
			return false
		}
		if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
			if fn, ok := used(p.info.Uses[sel.Sel]).(*types.Func); ok && fn == pacerFlushMethod {
				x := ast.Unparen(sel.X)
				if u, ok := x.(*ast.UnaryExpr); ok && u.Op == token.AND {
					x = ast.Unparen(u.X)
				}
				if matchFieldChain(p, x, baseVar, fields) {
					return true
				}
			}
		}
		if id := calleeIdent(call.Fun); id != nil {
			if fn, ok := used(p.info.Uses[id]).(*types.Func); ok && fn == pollFlushFunc {
				if len(call.Args) >= 1 {
					if u, ok := ast.Unparen(call.Args[0]).(*ast.UnaryExpr); ok && u.Op == token.AND {
						if matchFieldChain(p, u.X, baseVar, fields) {
							return true
						}
					}
				}
			}
		}
		return false
	}

	// First pass: summarize methods and functions on each pacer-bearing struct:
	// - flushMethods[fn][pathName]: fn unconditionally flushes recv.<pathName>
	// - stepMethods[fn][pathName]: fn may step recv.<pathName>
	// - stepFuncs[fn]: map of paramIdx -> set of pathNames stepped by fn
	// - ctorSteps[fn][pathName]: constructor returning T/*T steps <pathName> before returning
	flushMethods := map[*types.Func]map[string]bool{}
	stepMethods := map[*types.Func]map[string]bool{}
	stepFuncs := map[*types.Func]map[int]map[string]bool{}
	ctorSteps := map[*types.Func]map[string]bool{}

	type funcSummaryEntry struct {
		p    *checkedPackage
		fn   *ast.FuncDecl
		fobj *types.Func
	}
	var allFuncs []funcSummaryEntry
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isLoopPollingTargetPkg(p.path) && p.path != modulePath+"/internal/poll" {
			continue
		}
		for _, file := range p.files {
			if p.isValidationFile(file) || strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				if fobj, ok := p.info.Defs[fn.Name].(*types.Func); ok {
					allFuncs = append(allFuncs, funcSummaryEntry{p: p, fn: fn, fobj: fobj.Origin()})
				}
			}
		}
	}

	// Fixed-point propagation for flushMethods, stepMethods, stepFuncs, ctorSteps.
	for range 6 {
		changed := false
		for _, entry := range allFuncs {
			p, fn, fobj := entry.p, entry.fn, entry.fobj
			sig, _ := fobj.Type().(*types.Signature)
			if sig == nil {
				continue
			}

			// Helper: check if call flushes baseVar.<path>.
			callFlushes := func(call *ast.CallExpr, baseVar *types.Var, path pacerFieldPath) bool {
				if isDirectPacerFlush(p, call, baseVar, path.fields) {
					return true
				}
				sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
				if !ok {
					return false
				}
				callee, ok := used(p.info.Uses[sel.Sel]).(*types.Func)
				if !ok || !flushMethods[callee][path.name] {
					// Check sub-field method flush, e.g. it.stream.Flush(p) for path "stream.pace".
					if len(path.fields) > 1 {
						subName := strings.Join(strings.Split(path.name, ".")[1:], ".")
						if flushMethods[callee][subName] && matchFieldChain(p, sel.X, baseVar, path.fields[:1]) {
							return true
						}
					}
					return false
				}
				x := ast.Unparen(sel.X)
				if u, ok := x.(*ast.UnaryExpr); ok && u.Op == token.AND {
					x = ast.Unparen(u.X)
				}
				id, ok := x.(*ast.Ident)
				return ok && p.info.Uses[id] == baseVar
			}

			// Helper: check if expr references baseVar.<path> (excluding flush calls) or calls a stepping method/func.
			bodyStepsVar := func(body *ast.BlockStmt, baseVar *types.Var, tn *types.TypeName, path pacerFieldPath) bool {
				found := false
				ast.Inspect(body, func(n ast.Node) bool {
					if found {
						return false
					}
					call, ok := n.(*ast.CallExpr)
					if ok {
						if callFlushes(call, baseVar, path) {
							return false
						}
						if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
							if callee, ok := used(p.info.Uses[sel.Sel]).(*types.Func); ok {
								x := ast.Unparen(sel.X)
								if u, ok := x.(*ast.UnaryExpr); ok && u.Op == token.AND {
									x = ast.Unparen(u.X)
								}
								if id, ok := x.(*ast.Ident); ok && p.info.Uses[id] == baseVar {
									if stepMethods[callee][path.name] {
										found = true
										return false
									}
								}
								if len(path.fields) > 1 {
									subName := strings.Join(strings.Split(path.name, ".")[1:], ".")
									if stepMethods[callee][subName] && matchFieldChain(p, x, baseVar, path.fields[:1]) {
										found = true
										return false
									}
								}
							}
						}
						if id := calleeIdent(call.Fun); id != nil {
							if callee, ok := used(p.info.Uses[id]).(*types.Func); ok {
								if pm := stepFuncs[callee]; pm != nil {
									for idx, arg := range call.Args {
										if !pm[idx][path.name] {
											continue
										}
										a := ast.Unparen(arg)
										if u, ok := a.(*ast.UnaryExpr); ok && u.Op == token.AND {
											a = ast.Unparen(u.X)
										}
										if aid, ok := a.(*ast.Ident); ok && p.info.Uses[aid] == baseVar {
											found = true
											return false
										}
									}
								}
							}
						}
						return true
					}
					if sel, ok := n.(*ast.SelectorExpr); ok {
						if matchFieldChain(p, sel, baseVar, path.fields) {
							found = true
							return false
						}
					}
					return true
				})
				return found
			}

			// Receiver methods on a pacer-bearing struct.
			if fn.Recv != nil && len(fn.Recv.List) > 0 && len(fn.Recv.List[0].Names) > 0 {
				recvVar, _ := p.info.Defs[fn.Recv.List[0].Names[0]].(*types.Var)
				if recvVar != nil {
					if tn, _ := unwrapNamedStruct(recvVar.Type()); tn != nil && len(structPacers[tn]) > 0 {
						for _, path := range structPacers[tn] {
							// Check if the method unconditionally flushes recv.<path> at top-level or via defer.
							flushes := false
							for _, stmt := range fn.Body.List {
								switch st := stmt.(type) {
								case *ast.ExprStmt:
									if call, ok := ast.Unparen(st.X).(*ast.CallExpr); ok && callFlushes(call, recvVar, path) {
										flushes = true
									}
								case *ast.DeferStmt:
									if callFlushes(st.Call, recvVar, path) {
										flushes = true
									} else if lit, ok := ast.Unparen(st.Call.Fun).(*ast.FuncLit); ok && lit.Body != nil {
										for _, ds := range lit.Body.List {
											if _, isRet := ds.(*ast.ReturnStmt); isRet {
												break
											}
											if es, ok := ds.(*ast.ExprStmt); ok {
												if call, ok := ast.Unparen(es.X).(*ast.CallExpr); ok && callFlushes(call, recvVar, path) {
													flushes = true
													break
												}
											}
										}
									}
								}
								if flushes {
									break
								}
							}
							if flushes {
								if flushMethods[fobj] == nil {
									flushMethods[fobj] = map[string]bool{}
								}
								if !flushMethods[fobj][path.name] {
									flushMethods[fobj][path.name] = true
									changed = true
								}
							} else if bodyStepsVar(fn.Body, recvVar, tn, path) {
								if stepMethods[fobj] == nil {
									stepMethods[fobj] = map[string]bool{}
								}
								if !stepMethods[fobj][path.name] {
									stepMethods[fobj][path.name] = true
									changed = true
								}
							}
						}
					}
				}
			}

			// Functions taking *T or T as a parameter.
			paramIdx := 0
			if fn.Type.Params != nil {
				for _, field := range fn.Type.Params.List {
					if len(field.Names) == 0 {
						paramIdx++
						continue
					}
					for _, name := range field.Names {
						if pv, ok := p.info.Defs[name].(*types.Var); ok {
							if tn, _ := unwrapNamedStruct(pv.Type()); tn != nil && len(structPacers[tn]) > 0 {
								for _, path := range structPacers[tn] {
									if bodyStepsVar(fn.Body, pv, tn, path) {
										if stepFuncs[fobj] == nil {
											stepFuncs[fobj] = map[int]map[string]bool{}
										}
										if stepFuncs[fobj][paramIdx] == nil {
											stepFuncs[fobj][paramIdx] = map[string]bool{}
										}
										if !stepFuncs[fobj][paramIdx][path.name] {
											stepFuncs[fobj][paramIdx][path.name] = true
											changed = true
										}
									}
								}
							}
						}
						paramIdx++
					}
				}
			}

			// Constructors returning T or *T that step a local variable before returning it.
			if sig.Results().Len() == 1 {
				if tn, _ := unwrapNamedStruct(sig.Results().At(0).Type()); tn != nil && len(structPacers[tn]) > 0 {
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						ret, ok := n.(*ast.ReturnStmt)
						if !ok || len(ret.Results) != 1 {
							return true
						}
						res := ast.Unparen(ret.Results[0])
						if u, ok := res.(*ast.UnaryExpr); ok && u.Op == token.AND {
							res = ast.Unparen(u.X)
						}
						id, ok := res.(*ast.Ident)
						if !ok {
							return true
						}
						rv, ok := p.info.Uses[id].(*types.Var)
						if !ok {
							return true
						}
						for _, path := range structPacers[tn] {
							if bodyStepsVar(fn.Body, rv, tn, path) {
								if ctorSteps[fobj] == nil {
									ctorSteps[fobj] = map[string]bool{}
								}
								if !ctorSteps[fobj][path.name] {
									ctorSteps[fobj][path.name] = true
									changed = true
								}
							}
						}
						return true
					})
				}
			}
		}
		if !changed {
			break
		}
	}

	type pacerState struct {
		reachable bool
		dirty     bool
		deferred  bool
	}
	joinState := func(a, b pacerState) pacerState {
		if !a.reachable {
			return b
		}
		if !b.reachable {
			return a
		}
		return pacerState{
			reachable: true,
			dirty:     a.dirty || b.dirty,
			deferred:  a.deferred && b.deferred,
		}
	}

	type localStructDecl struct {
		v           *types.Var
		tn          *types.TypeName
		declBlock   *ast.BlockStmt
		declIdx     int
		inLoop      bool
		initDirtyFn func(pathName string) bool
	}

	var violations []structPacerViolation

	checkFuncBody := func(p *checkedPackage, owner string, body *ast.BlockStmt) {
		// Class A: flag any direct overwrite of a poll.Pacer struct field (e.g. c.pace = poll.Pacer{}).
		ast.Inspect(body, func(n ast.Node) bool {
			if _, isLit := n.(*ast.FuncLit); isLit {
				return false
			}
			assign, ok := n.(*ast.AssignStmt)
			if !ok || assign.Tok != token.ASSIGN {
				return true
			}
			for _, lhs := range assign.Lhs {
				sel, ok := ast.Unparen(lhs).(*ast.SelectorExpr)
				if !ok {
					continue
				}
				if isPacerType(p.info.TypeOf(sel)) {
					violations = append(violations, structPacerViolation{
						owner:  owner,
						target: types.ExprString(sel),
						reason: "overwrites poll.Pacer field directly without flushing",
						pos:    p.fset.Position(assign.Pos()),
					})
				}
			}
			return true
		})

		// Class B: collect local variables owning a pacer-bearing struct (not returned to caller).
		returnedVars := map[*types.Var]bool{}
		ast.Inspect(body, func(n ast.Node) bool {
			if _, isLit := n.(*ast.FuncLit); isLit {
				return false
			}
			ret, ok := n.(*ast.ReturnStmt)
			if !ok {
				return true
			}
			for _, res := range ret.Results {
				r := ast.Unparen(res)
				if u, ok := r.(*ast.UnaryExpr); ok && u.Op == token.AND {
					r = ast.Unparen(u.X)
				}
				if id, ok := r.(*ast.Ident); ok {
					if v, ok := p.info.Uses[id].(*types.Var); ok {
						returnedVars[v] = true
					}
				}
			}
			return true
		})

		rhsInitDirty := func(rhs ast.Expr) func(string) bool {
			call, ok := ast.Unparen(rhs).(*ast.CallExpr)
			if !ok {
				return nil
			}
			id := calleeIdent(call.Fun)
			if id == nil {
				return nil
			}
			callee, ok := used(p.info.Uses[id]).(*types.Func)
			if !ok || ctorSteps[callee] == nil {
				return nil
			}
			return func(pathName string) bool {
				return ctorSteps[callee][pathName]
			}
		}

		// isLocalOwnerRHS reports whether rhs constructs a fresh local T or *T (as opposed to
		// aliasing a field or parameter owned elsewhere).
		isLocalOwnerRHS := func(rhs ast.Expr) bool {
			r := ast.Unparen(rhs)
			switch e := r.(type) {
			case *ast.CompositeLit:
				return true
			case *ast.UnaryExpr:
				if e.Op == token.AND {
					_, ok := ast.Unparen(e.X).(*ast.CompositeLit)
					return ok
				}
			case *ast.CallExpr:
				if id, ok := ast.Unparen(e.Fun).(*ast.Ident); ok && id.Name == "new" {
					return true
				}
				if id := calleeIdent(e.Fun); id != nil {
					if _, ok := used(p.info.Uses[id]).(*types.Func); ok {
						return true
					}
				}
			}
			return false
		}

		var decls []localStructDecl
		var collectDecls func(block *ast.BlockStmt, inLoop bool)
		collectDecls = func(block *ast.BlockStmt, inLoop bool) {
			if block == nil {
				return
			}
			var walkStmt func(stmt ast.Stmt, idx int, parentBlock *ast.BlockStmt, loop bool)
			walkStmt = func(stmt ast.Stmt, idx int, parentBlock *ast.BlockStmt, loop bool) {
				if stmt == nil {
					return
				}
				switch s := stmt.(type) {
				case *ast.DeclStmt:
					gd, ok := s.Decl.(*ast.GenDecl)
					if !ok || gd.Tok != token.VAR {
						return
					}
					for _, spec := range gd.Specs {
						vs, ok := spec.(*ast.ValueSpec)
						if !ok {
							continue
						}
						for j, name := range vs.Names {
							v, ok := p.info.Defs[name].(*types.Var)
							if !ok || returnedVars[v] {
								continue
							}
							// Only value declarations (`var x T`) or locally constructed `*T`.
							_, isPtr := types.Unalias(v.Type()).(*types.Pointer)
							if isPtr && (j >= len(vs.Values) || !isLocalOwnerRHS(vs.Values[j])) {
								continue
							}
							if tn, _ := unwrapNamedStruct(v.Type()); tn != nil && len(structPacers[tn]) > 0 {
								var initFn func(string) bool
								if j < len(vs.Values) {
									initFn = rhsInitDirty(vs.Values[j])
								}
								decls = append(decls, localStructDecl{
									v:           v,
									tn:          tn,
									declBlock:   parentBlock,
									declIdx:     idx,
									inLoop:      loop,
									initDirtyFn: initFn,
								})
							}
						}
					}
				case *ast.AssignStmt:
					if s.Tok == token.DEFINE {
						for j, lhs := range s.Lhs {
							id, ok := ast.Unparen(lhs).(*ast.Ident)
							if !ok {
								continue
							}
							v, ok := p.info.Defs[id].(*types.Var)
							if !ok || returnedVars[v] {
								continue
							}
							var rhs ast.Expr
							if len(s.Rhs) == len(s.Lhs) {
								rhs = s.Rhs[j]
							} else if len(s.Rhs) == 1 {
								rhs = s.Rhs[0]
							}
							if rhs == nil || !isLocalOwnerRHS(rhs) {
								continue
							}
							if tn, _ := unwrapNamedStruct(v.Type()); tn != nil && len(structPacers[tn]) > 0 {
								decls = append(decls, localStructDecl{
									v:           v,
									tn:          tn,
									declBlock:   parentBlock,
									declIdx:     idx,
									inLoop:      loop,
									initDirtyFn: rhsInitDirty(rhs),
								})
							}
						}
					}
				case *ast.BlockStmt:
					collectDecls(s, loop)
				case *ast.IfStmt:
					collectDecls(s.Body, loop)
					if s.Else != nil {
						walkStmt(s.Else, -1, nil, loop)
					}
				case *ast.ForStmt:
					collectDecls(s.Body, true)
				case *ast.RangeStmt:
					collectDecls(s.Body, true)
				case *ast.SwitchStmt:
					for _, cc := range s.Body.List {
						if clause, ok := cc.(*ast.CaseClause); ok {
							for i, cs := range clause.Body {
								walkStmt(cs, i, &ast.BlockStmt{Lbrace: clause.Colon, List: clause.Body, Rbrace: clause.End()}, loop)
							}
						}
					}
				case *ast.TypeSwitchStmt:
					for _, cc := range s.Body.List {
						if clause, ok := cc.(*ast.CaseClause); ok {
							for i, cs := range clause.Body {
								walkStmt(cs, i, &ast.BlockStmt{Lbrace: clause.Colon, List: clause.Body, Rbrace: clause.End()}, loop)
							}
						}
					}
				case *ast.SelectStmt:
					for _, cc := range s.Body.List {
						if clause, ok := cc.(*ast.CommClause); ok {
							for i, cs := range clause.Body {
								walkStmt(cs, i, &ast.BlockStmt{Lbrace: clause.Colon, List: clause.Body, Rbrace: clause.End()}, loop)
							}
						}
					}
				case *ast.LabeledStmt:
					walkStmt(s.Stmt, idx, parentBlock, loop)
				}
			}
			for i, stmt := range block.List {
				walkStmt(stmt, i, block, inLoop)
			}
		}
		collectDecls(body, false)

		for _, decl := range decls {
			v := decl.v
			for _, path := range structPacers[decl.tn] {
				isFlushCall := func(call *ast.CallExpr) bool {
					if isDirectPacerFlush(p, call, v, path.fields) {
						return true
					}
					sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
					if !ok {
						return false
					}
					callee, ok := used(p.info.Uses[sel.Sel]).(*types.Func)
					if !ok {
						return false
					}
					x := ast.Unparen(sel.X)
					if u, ok := x.(*ast.UnaryExpr); ok && u.Op == token.AND {
						x = ast.Unparen(u.X)
					}
					if id, ok := x.(*ast.Ident); ok && p.info.Uses[id] == v {
						if flushMethods[callee][path.name] {
							return true
						}
					}
					if len(path.fields) > 1 {
						subName := strings.Join(strings.Split(path.name, ".")[1:], ".")
						if flushMethods[callee][subName] && matchFieldChain(p, x, v, path.fields[:1]) {
							return true
						}
					}
					return false
				}

				isDeferFlush := func(d *ast.DeferStmt) bool {
					if isFlushCall(d.Call) {
						return true
					}
					lit, ok := ast.Unparen(d.Call.Fun).(*ast.FuncLit)
					if !ok || lit.Body == nil {
						return false
					}
					for _, stmt := range lit.Body.List {
						if _, isRet := stmt.(*ast.ReturnStmt); isRet {
							return false
						}
						if es, ok := stmt.(*ast.ExprStmt); ok {
							if call, ok := ast.Unparen(es.X).(*ast.CallExpr); ok && isFlushCall(call) {
								return true
							}
						}
					}
					return false
				}

				var reportedPos token.Pos
				var reportedReason string
				reportAt := func(pos token.Pos, reason string) {
					if reportedPos == token.NoPos {
						reportedPos = pos
						reportedReason = reason
					}
				}

				evalNode := func(root ast.Node, st pacerState) pacerState {
					if root == nil || !st.reachable {
						return st
					}
					ast.Inspect(root, func(n ast.Node) bool {
						if call, ok := n.(*ast.CallExpr); ok {
							if isFlushCall(call) {
								st.dirty = false
								return false
							}
							if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
								if callee, ok := used(p.info.Uses[sel.Sel]).(*types.Func); ok {
									x := ast.Unparen(sel.X)
									if u, ok := x.(*ast.UnaryExpr); ok && u.Op == token.AND {
										x = ast.Unparen(u.X)
									}
									if id, ok := x.(*ast.Ident); ok && p.info.Uses[id] == v {
										if stepMethods[callee][path.name] {
											st.dirty = true
										}
										return true
									}
									if len(path.fields) > 1 {
										subName := strings.Join(strings.Split(path.name, ".")[1:], ".")
										if stepMethods[callee][subName] && matchFieldChain(p, x, v, path.fields[:1]) {
											st.dirty = true
											return true
										}
									}
								}
							}
							if id := calleeIdent(call.Fun); id != nil {
								if callee, ok := used(p.info.Uses[id]).(*types.Func); ok {
									if pm := stepFuncs[callee]; pm != nil {
										for idx, arg := range call.Args {
											if !pm[idx][path.name] {
												continue
											}
											a := ast.Unparen(arg)
											if u, ok := a.(*ast.UnaryExpr); ok && u.Op == token.AND {
												a = ast.Unparen(u.X)
											}
											if aid, ok := a.(*ast.Ident); ok && p.info.Uses[aid] == v {
												st.dirty = true
											}
										}
									}
								}
							}
							return true
						}
						if sel, ok := n.(*ast.SelectorExpr); ok {
							if matchFieldChain(p, sel, v, path.fields) {
								st.dirty = true
							}
						}
						return true
					})
					return st
				}

				type breakTarget struct {
					label   string
					isLoop  bool
					breakSt pacerState
					contSt  pacerState
				}
				var targets []*breakTarget
				findTarget := func(label string, wantLoop bool) *breakTarget {
					for _, tgt := range slices.Backward(targets) {
						if label != "" {
							if tgt.label == label {
								return tgt
							}
						} else if !wantLoop || tgt.isLoop {
							return tgt
						}
					}
					return nil
				}

				var walkStmts func(stmts []ast.Stmt, st pacerState, pendingLabel string) pacerState
				walkStmts = func(stmts []ast.Stmt, st pacerState, pendingLabel string) pacerState {
					for _, stmt := range stmts {
						if !st.reachable {
							break
						}
						lbl := pendingLabel
						pendingLabel = ""
						switch s := stmt.(type) {
						case *ast.LabeledStmt:
							st = walkStmts([]ast.Stmt{s.Stmt}, st, s.Label.Name)
						case *ast.DeferStmt:
							if isDeferFlush(s) {
								st.deferred = true
							} else {
								st = evalNode(s.Call, st)
							}
						case *ast.AssignStmt:
							// Evaluate RHS first.
							for _, rhs := range s.Rhs {
								st = evalNode(rhs, st)
							}
							// Check if v itself is overwritten while dirty.
							overwritten := false
							var newDirty bool
							if s.Tok == token.ASSIGN {
								for j, lhs := range s.Lhs {
									if id, ok := ast.Unparen(lhs).(*ast.Ident); ok && p.info.Uses[id] == v {
										if st.dirty {
											reportAt(s.Pos(), "overwrites struct with unflushed poll.Pacer field")
										}
										overwritten = true
										if len(s.Rhs) == len(s.Lhs) {
											if fn := rhsInitDirty(s.Rhs[j]); fn != nil && fn(path.name) {
												newDirty = true
											}
										}
									}
								}
							}
							if overwritten {
								st.dirty = newDirty
							} else {
								for _, lhs := range s.Lhs {
									st = evalNode(lhs, st)
								}
							}
						case *ast.ReturnStmt:
							for _, res := range s.Results {
								st = evalNode(res, st)
							}
							if st.dirty && !st.deferred {
								reportAt(s.Pos(), "exits without flushing struct poll.Pacer field")
							}
							st.reachable = false
						case *ast.BranchStmt:
							switch s.Tok {
							case token.BREAK:
								label := ""
								if s.Label != nil {
									label = s.Label.Name
								}
								if tgt := findTarget(label, false); tgt != nil {
									tgt.breakSt = joinState(tgt.breakSt, st)
								} else if st.dirty && (!st.deferred || decl.inLoop) {
									reportAt(s.Pos(), "exits without flushing struct poll.Pacer field")
								}
								st.reachable = false
							case token.CONTINUE:
								label := ""
								if s.Label != nil {
									label = s.Label.Name
								}
								if tgt := findTarget(label, true); tgt != nil {
									tgt.contSt = joinState(tgt.contSt, st)
								} else if st.dirty && (!st.deferred || decl.inLoop) {
									reportAt(s.Pos(), "exits without flushing struct poll.Pacer field")
								}
								st.reachable = false
							case token.GOTO:
								if st.dirty && !st.deferred {
									reportAt(s.Pos(), "exits without flushing struct poll.Pacer field")
								}
								st.reachable = false
							}
						case *ast.BlockStmt:
							st = walkStmts(s.List, st, "")
						case *ast.IfStmt:
							st = evalNode(s.Init, st)
							st = evalNode(s.Cond, st)
							thenSt := walkStmts(s.Body.List, st, "")
							var elseSt pacerState
							if s.Else != nil {
								elseSt = walkStmts([]ast.Stmt{s.Else}, st, "")
							} else {
								elseSt = st
							}
							st = joinState(thenSt, elseSt)
						case *ast.ForStmt:
							st = evalNode(s.Init, st)
							st = evalNode(s.Cond, st)
							infinite := s.Cond == nil
							inSt := st
							var exitSt pacerState
							if !infinite {
								exitSt = st
							}
							for range 3 {
								tgt := &breakTarget{label: lbl, isLoop: true}
								targets = append(targets, tgt)
								bodyOut := walkStmts(s.Body.List, inSt, "")
								targets = targets[:len(targets)-1]
								contSt := joinState(bodyOut, tgt.contSt)
								contSt = evalNode(s.Post, contSt)
								contSt = evalNode(s.Cond, contSt)
								exitSt = joinState(exitSt, tgt.breakSt)
								if !infinite {
									exitSt = joinState(exitSt, contSt)
								}
								nextIn := joinState(inSt, contSt)
								if nextIn == inSt {
									break
								}
								inSt = nextIn
							}
							st = exitSt
						case *ast.RangeStmt:
							st = evalNode(s.X, st)
							inSt := st
							exitSt := st
							for range 3 {
								tgt := &breakTarget{label: lbl, isLoop: true}
								targets = append(targets, tgt)
								bodyOut := walkStmts(s.Body.List, inSt, "")
								targets = targets[:len(targets)-1]
								contSt := joinState(bodyOut, tgt.contSt)
								exitSt = joinState(exitSt, tgt.breakSt)
								exitSt = joinState(exitSt, contSt)
								nextIn := joinState(inSt, contSt)
								if nextIn == inSt {
									break
								}
								inSt = nextIn
							}
							st = exitSt
						case *ast.SwitchStmt:
							st = evalNode(s.Init, st)
							st = evalNode(s.Tag, st)
							tgt := &breakTarget{label: lbl, isLoop: false}
							targets = append(targets, tgt)
							var exitSt pacerState
							hasDefault := false
							var fallSt pacerState
							for _, cc := range s.Body.List {
								clause, ok := cc.(*ast.CaseClause)
								if !ok {
									continue
								}
								caseIn := st
								for _, expr := range clause.List {
									caseIn = evalNode(expr, caseIn)
								}
								if len(clause.List) == 0 {
									hasDefault = true
								}
								caseIn = joinState(caseIn, fallSt)
								fallSt = pacerState{}
								hasFallthrough := len(clause.Body) > 0
								if hasFallthrough {
									br, ok := clause.Body[len(clause.Body)-1].(*ast.BranchStmt)
									hasFallthrough = ok && br.Tok == token.FALLTHROUGH
								}
								out := walkStmts(clause.Body, caseIn, "")
								if hasFallthrough {
									fallSt = out
								} else {
									exitSt = joinState(exitSt, out)
								}
							}
							targets = targets[:len(targets)-1]
							exitSt = joinState(exitSt, tgt.breakSt)
							if !hasDefault {
								exitSt = joinState(exitSt, st)
							}
							st = exitSt
						case *ast.TypeSwitchStmt:
							st = evalNode(s.Init, st)
							st = evalNode(s.Assign, st)
							tgt := &breakTarget{label: lbl, isLoop: false}
							targets = append(targets, tgt)
							var exitSt pacerState
							hasDefault := false
							for _, cc := range s.Body.List {
								clause, ok := cc.(*ast.CaseClause)
								if !ok {
									continue
								}
								if len(clause.List) == 0 {
									hasDefault = true
								}
								out := walkStmts(clause.Body, st, "")
								exitSt = joinState(exitSt, out)
							}
							targets = targets[:len(targets)-1]
							exitSt = joinState(exitSt, tgt.breakSt)
							if !hasDefault {
								exitSt = joinState(exitSt, st)
							}
							st = exitSt
						case *ast.SelectStmt:
							tgt := &breakTarget{label: lbl, isLoop: false}
							targets = append(targets, tgt)
							var exitSt pacerState
							for _, cc := range s.Body.List {
								clause, ok := cc.(*ast.CommClause)
								if !ok {
									continue
								}
								caseIn := evalNode(clause.Comm, st)
								out := walkStmts(clause.Body, caseIn, "")
								exitSt = joinState(exitSt, out)
							}
							targets = targets[:len(targets)-1]
							exitSt = joinState(exitSt, tgt.breakSt)
							st = exitSt
						default:
							st = evalNode(s, st)
							if isTerminatingExprStmt(s) {
								st.reachable = false
							}
						}
					}
					return st
				}

				initDirty := decl.initDirtyFn != nil && decl.initDirtyFn(path.name)
				out := walkStmts(decl.declBlock.List[decl.declIdx+1:], pacerState{reachable: true, dirty: initDirty}, "")
				if out.reachable && out.dirty && (!out.deferred || decl.inLoop) {
					reportAt(decl.declBlock.Rbrace, "exits without flushing struct poll.Pacer field")
				}
				if reportedPos != token.NoPos {
					violations = append(violations, structPacerViolation{
						owner:  owner,
						target: v.Name() + "." + path.name,
						reason: reportedReason,
						pos:    p.fset.Position(reportedPos),
					})
				}
			}
		}
	}

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isLoopPollingTargetPkg(p.path) && p.path != modulePath+"/internal/poll" {
			continue
		}
		onceOnly := collectOnceOnlyFuncs(p)
		for _, file := range p.files {
			if p.isValidationFile(file) || strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				if fn.Name.Name == "init" {
					continue
				}
				fobj, _ := p.info.Defs[fn.Name].(*types.Func)
				if fobj != nil && onceOnly[fobj] {
					continue
				}
				owner := shortOwner(p, fn)
				checkFuncBody(p, owner, fn.Body)
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && isSyncOnceCall(p, call) {
						return false
					}
					if lit, ok := n.(*ast.FuncLit); ok && lit.Body != nil {
						checkFuncBody(p, owner, lit.Body)
					}
					return true
				})
			}
		}
	}
	return violations
}

// TestStructPacerFlushedUnit verifies checkStructPacerFlushed on synthetic structs covering
// explicit flush, defer flush, flushing helper method, direct field overwrite, struct
// reassignment while dirty, early return, and unused pacer.
func TestStructPacerFlushedUnit(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	type srcPkg struct {
		path string
		src  string
	}
	sources := []srcPkg{
		{
			path: modulePath + "/internal/poll",
			src: `package poll
type Poller interface { Poll() }
type Mode interface { Poll(); isPollMode() }
type Pacer struct { steps int }
func (p *Pacer) Step(Poller) {}
func (p *Pacer) Flush(Poller) {}
func Step[P Mode](*Pacer, P) {}
func Flush[P Mode](*Pacer, P) {}
`,
		},
		{
			path: modulePath,
			src: `package ekuma
import "github.com/hajimehoshi/ekuma/internal/poll"

type scanner struct {
	p    poll.Poller
	pace poll.Pacer
}

func (s *scanner) step() { s.pace.Step(s.p) }
func (s *scanner) flush() { s.pace.Flush(s.p) }
func (s *scanner) badReset() { s.pace = poll.Pacer{} }

func newScanner(p poll.Poller) scanner {
	s := scanner{p: p}
	s.step()
	return s
}

func GoodExplicit(p poll.Poller, n int) {
	s := scanner{p: p}
	for range n {
		s.step()
	}
	s.pace.Flush(p)
}

func GoodDefer(p poll.Poller, n int) int {
	s := newScanner(p)
	defer s.pace.Flush(p)
	for i := range n {
		s.step()
		if i == 5 {
			return i
		}
	}
	return n
}

func GoodFlushBeforeOverwrite(p poll.Poller, n int) {
	s := scanner{p: p}
	for range n {
		s.step()
	}
	s.flush()
	s = scanner{p: p}
	s.step()
	s.flush()
}

func GoodUnused(p poll.Poller) {
	s := scanner{p: p}
	_ = s
}

func BadUnflushedExit(p poll.Poller, n int) {
	s := scanner{p: p}
	for range n {
		s.step()
	}
}

func BadUnflushedCtor(p poll.Poller) {
	s := newScanner(p)
	_ = s
}

func BadOverwriteDirty(p poll.Poller, n int) {
	s := scanner{p: p}
	for range n {
		s.step()
	}
	s = scanner{p: p}
	s.flush()
}

func BadEarlyReturn(p poll.Poller, n int) int {
	s := scanner{p: p}
	for i := range n {
		s.step()
		if i == 5 {
			return i
		}
	}
	s.flush()
	return n
}
`,
		},
	}

	imported := mapImporter{}
	var pkgs []checkedPackage
	for _, sp := range sources {
		f, err := parser.ParseFile(fset, sp.path+".go", sp.src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", sp.path, err)
		}
		info := &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Instances:  map[*ast.Ident]types.Instance{},
		}
		cfg := types.Config{
			Importer: imported,
		}
		pkg, err := cfg.Check(sp.path, fset, []*ast.File{f}, info)
		if err != nil {
			t.Fatalf("typecheck %s: %v", sp.path, err)
		}
		imported[sp.path] = pkg
		pkgs = append(pkgs, checkedPackage{
			path:  sp.path,
			fset:  fset,
			files: []*ast.File{f},
			pkg:   pkg,
			info:  *info,
		})
	}

	prog := &program{pkgs: pkgs}
	violations := checkStructPacerFlushed(t, prog)
	got := map[string]bool{}
	for _, v := range violations {
		got[v.owner] = true
	}
	wantFail := []string{
		"ekuma.scanner.badReset",
		"ekuma.BadUnflushedExit",
		"ekuma.BadUnflushedCtor",
		"ekuma.BadOverwriteDirty",
		"ekuma.BadEarlyReturn",
	}
	for _, name := range wantFail {
		if !got[name] {
			t.Errorf("expected violation for %s, got none (violations: %+v)", name, violations)
		}
	}
	wantPass := []string{
		"ekuma.GoodExplicit",
		"ekuma.GoodDefer",
		"ekuma.GoodFlushBeforeOverwrite",
		"ekuma.GoodUnused",
	}
	for _, name := range wantPass {
		if got[name] {
			t.Errorf("unexpected violation for %s (violations: %+v)", name, violations)
		}
	}
}

// unaccountedPollAtAllowlist lists non-test functions that call agent.PollAt or
// heap.PollerPollAtIndex without a residual accounting call in the same function,
// each with a documented justification.
var unaccountedPollAtAllowlist = map[string]string{
	"builtin.getAt":                          "single-step index accessor; callers pace loops and charge residuals via FinishPollAt",
	"builtin.hasAt":                          "single-step index accessor; callers pace loops and charge residuals via FinishPollAt",
	"builtin.getPresentAt":                   "single-step index accessor; callers pace loops and charge residuals via FinishPollAt",
	"builtin.putAt":                          "single-step index mutator; callers pace loops and charge residuals via FinishPollAt",
	"builtin.storeAt":                        "single-step TypedArray mutator; callers pace loops and charge residuals via FinishPollAt",
	"runtime/engine.arrayIteratorStep":       "single-step array iterator advancement; callers poll and flush at loop exit",
	"runtime/quiet.ArrayIterator.StepPlain":  "single-step plain array/TypedArray iterator advancement; callers poll and flush",
	"runtime/quiet.ArrayIterator.stepShared": "single-step shared TypedArray iterator advancement; callers poll and flush",
}

type pollAtViolation struct {
	owner  string
	reason string
	pos    token.Position
}

// TestPollAtResidualAccounting checks that every function calling agent.PollAt or
// heap.PollerPollAtIndex accounts for residual sub-interval steps along every normal
// control-flow path (including early returns, fallthrough, and between sequential loops)
// via FinishPollAt, PollerFinishPollAt, ChargeWork, or poll.Work, unless allowlisted.
func TestPollAtResidualAccounting(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		violations := checkPollAtResidualAccounting(t, prog)
		usedAllow := map[string]bool{}
		for _, v := range violations {
			if unaccountedPollAtAllowlist[v.owner] != "" {
				usedAllow[v.owner] = true
				continue
			}
			t.Errorf("%v: %s %s", v.pos, v.owner, v.reason)
		}
		for _, name := range slices.Sorted(maps.Keys(unaccountedPollAtAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no unaccountedPollAtAllowlist entry", name)
			}
		}
	})
}

// checkPollAtResidualAccounting runs a forward control-flow analysis over every checked
// function and nested FuncLit body. Calling agent.PollAt or heap.PollerPollAtIndex marks
// the state dirty; calling a residual accounting helper clears dirty (or marks deferred
// when invoked via defer).
//
// Intentional hot-path threshold guards of the form
// `if steps >= K { FinishPollAt(steps) }` (or `>`, `<`, `<=` against a non-negative
// constant K <= poll.Interval, or `steps != 0`) are treated as clearing dirty on the
// fall-through path when the if-body flushes, because uncharged steps below K are
// provably bounded by a small constant.
func checkPollAtResidualAccounting(t *testing.T, prog *program) []pollAtViolation {
	t.Helper()

	pollAtFuncs := map[types.Object]bool{}
	for _, name := range []string{
		"agent.PollAt",
		"PollerPollAtIndex",
	} {
		for _, obj := range prog.function(t, name) {
			pollAtFuncs[used(obj)] = true
		}
	}

	pollAtWrapperFuncs := map[types.Object]bool{}
	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isLoopPollingTargetPkg(p.path) {
			continue
		}
		for _, file := range p.files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				if unaccountedPollAtAllowlist[shortOwner(p, fn)] != "" {
					if fobj, ok := p.info.Defs[fn.Name].(*types.Func); ok {
						pollAtWrapperFuncs[used(fobj)] = true
					}
				}
			}
		}
	}

	residualFuncs := map[types.Object]bool{}
	for _, name := range []string{
		"agent.FinishPollAt",
		"agent.ChargeWork",
		"PollerFinishPollAt",
		"Poller.ChargeWork",
		"Context.ChargeWork",
	} {
		for _, obj := range prog.function(t, name) {
			residualFuncs[used(obj)] = true
		}
	}
	for _, p := range prog.pkgs {
		if p.path == modulePath+"/internal/poll" {
			for _, name := range []string{"Work", "Flush"} {
				if fn, ok := p.pkg.Scope().Lookup(name).(*types.Func); ok {
					residualFuncs[used(fn)] = true
				}
			}
			if pt, ok := p.pkg.Scope().Lookup("Pacer").(*types.TypeName); ok {
				if named, ok := pt.Type().(*types.Named); ok {
					for m := range named.Methods() {
						if m.Name() == "Flush" {
							residualFuncs[used(m)] = true
						}
					}
				}
			}
			break
		}
	}

	calleeIdent := func(expr ast.Expr) *ast.Ident {
		switch fun := ast.Unparen(expr).(type) {
		case *ast.Ident:
			return fun
		case *ast.SelectorExpr:
			return fun.Sel
		case *ast.IndexExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		case *ast.IndexListExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		}
		return nil
	}

	isTerminatingExprStmt := func(stmt ast.Stmt) bool {
		es, ok := stmt.(*ast.ExprStmt)
		if !ok {
			return false
		}
		call, ok := ast.Unparen(es.X).(*ast.CallExpr)
		if !ok {
			return false
		}
		switch fun := ast.Unparen(call.Fun).(type) {
		case *ast.Ident:
			return fun.Name == "panic"
		case *ast.SelectorExpr:
			return strings.HasPrefix(fun.Sel.Name, "Throw")
		}
		return false
	}

	// isSmallThresholdGuard reports whether cond compares a step/index expression
	// against a small non-negative constant (<= poll.Interval) such that the false
	// branch is provably bounded (e.g. `step >= execFastProtoWalkLimit`, `step > 0`,
	// `step != 0`).
	isSmallThresholdGuard := func(p *checkedPackage, cond ast.Expr) bool {
		bin, ok := ast.Unparen(cond).(*ast.BinaryExpr)
		if !ok {
			return false
		}
		constIntInRange := func(expr ast.Expr, maxVal int64) bool {
			tv, ok := p.info.Types[ast.Unparen(expr)]
			if !ok || tv.Value == nil || tv.Value.Kind() != constant.Int {
				return false
			}
			n, ok := constant.Int64Val(tv.Value)
			return ok && n >= 0 && n <= maxVal
		}
		switch bin.Op {
		case token.GTR, token.GEQ:
			return constIntInRange(bin.Y, poll.Interval)
		case token.LSS, token.LEQ:
			return constIntInRange(bin.X, poll.Interval)
		case token.NEQ:
			return constIntInRange(bin.X, 0) || constIntInRange(bin.Y, 0)
		}
		return false
	}

	type pollAtState struct {
		reachable      bool
		dirty          bool
		dirtyVar       *types.Var
		completedDirty bool
		completedVar   *types.Var
		deferred       bool
	}
	joinState := func(a, b pollAtState) pollAtState {
		if !a.reachable {
			return b
		}
		if !b.reachable {
			return a
		}
		var dirtyVar *types.Var
		switch {
		case a.dirty && b.dirty:
			if a.dirtyVar == b.dirtyVar {
				dirtyVar = a.dirtyVar
			}
		case a.dirty:
			dirtyVar = a.dirtyVar
		case b.dirty:
			dirtyVar = b.dirtyVar
		}
		var completedVar *types.Var
		switch {
		case a.completedDirty && b.completedDirty:
			if a.completedVar == b.completedVar {
				completedVar = a.completedVar
			}
		case a.completedDirty:
			completedVar = a.completedVar
		case b.completedDirty:
			completedVar = b.completedVar
		}
		return pollAtState{
			reachable:      true,
			dirty:          a.dirty || b.dirty,
			dirtyVar:       dirtyVar,
			completedDirty: a.completedDirty || b.completedDirty,
			completedVar:   completedVar,
			deferred:       a.deferred && b.deferred,
		}
	}

	pollAtArgVar := func(p *checkedPackage, call *ast.CallExpr) *types.Var {
		if len(call.Args) == 0 {
			return nil
		}
		expr := ast.Unparen(call.Args[len(call.Args)-1])
		if conv, ok := expr.(*ast.CallExpr); ok && len(conv.Args) == 1 && p.info.Types[conv.Fun].IsType() {
			expr = ast.Unparen(conv.Args[0])
		}
		id, ok := expr.(*ast.Ident)
		if !ok {
			return nil
		}
		v, _ := p.info.Uses[id].(*types.Var)
		return v
	}

	var violations []pollAtViolation

	checkFuncBody := func(p *checkedPackage, owner string, body *ast.BlockStmt) {
		if body == nil {
			return
		}
		isPollAtCall := func(call *ast.CallExpr) bool {
			if call == nil {
				return false
			}
			id := calleeIdent(call.Fun)
			return id != nil && pollAtFuncs[used(p.info.Uses[id])]
		}
		isPollAtWrapperCall := func(call *ast.CallExpr) bool {
			if call == nil {
				return false
			}
			id := calleeIdent(call.Fun)
			return id != nil && pollAtWrapperFuncs[used(p.info.Uses[id])]
		}
		isResidualCall := func(call *ast.CallExpr) bool {
			if call == nil {
				return false
			}
			id := calleeIdent(call.Fun)
			return id != nil && residualFuncs[used(p.info.Uses[id])]
		}
		isDeferResidual := func(d *ast.DeferStmt) bool {
			if isResidualCall(d.Call) {
				return true
			}
			lit, ok := ast.Unparen(d.Call.Fun).(*ast.FuncLit)
			if !ok || lit.Body == nil {
				return false
			}
			for _, stmt := range lit.Body.List {
				if _, isRet := stmt.(*ast.ReturnStmt); isRet {
					return false
				}
				if es, ok := stmt.(*ast.ExprStmt); ok {
					if call, ok := ast.Unparen(es.X).(*ast.CallExpr); ok && isResidualCall(call) {
						return true
					}
				}
			}
			return false
		}

		var reportedPos token.Pos
		var reportedReason string
		reportAt := func(pos token.Pos, reason string) {
			if reportedPos == token.NoPos {
				reportedPos = pos
				reportedReason = reason
			}
		}

		var loopCalledPollAtStack []bool
		evalNode := func(root ast.Node, st pollAtState) pollAtState {
			if root == nil || !st.reachable {
				return st
			}
			ast.Inspect(root, func(n ast.Node) bool {
				if _, isLit := n.(*ast.FuncLit); isLit {
					return false
				}
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if isResidualCall(call) {
					st.dirty = false
					st.dirtyVar = nil
					st.completedDirty = false
					st.completedVar = nil
					return true
				}
				if isPollAtCall(call) || (len(loopCalledPollAtStack) > 0 && isPollAtWrapperCall(call)) {
					v := pollAtArgVar(p, call)
					if st.completedDirty && (v == nil || st.completedVar == nil || v != st.completedVar) {
						reportAt(call.Pos(), "calls PollAt/PollerPollAtIndex while residual steps from an earlier loop are unaccounted")
					}
					if !st.dirty {
						st.dirty = true
						st.dirtyVar = v
					} else if st.dirtyVar != v {
						st.dirtyVar = nil
					}
					for i := range loopCalledPollAtStack {
						loopCalledPollAtStack[i] = true
					}
					return true
				}
				return true
			})
			return st
		}

		type breakTarget struct {
			label   string
			isLoop  bool
			breakSt pollAtState
			contSt  pollAtState
		}

		var targets []*breakTarget
		findTarget := func(label string, wantLoop bool) *breakTarget {
			for _, tgt := range slices.Backward(targets) {
				if label != "" {
					if tgt.label == label {
						return tgt
					}
				} else if !wantLoop || tgt.isLoop {
					return tgt
				}
			}
			return nil
		}

		var walkStmts func(stmts []ast.Stmt, st pollAtState, pendingLabel string) pollAtState
		walkStmts = func(stmts []ast.Stmt, st pollAtState, pendingLabel string) pollAtState {
			for _, stmt := range stmts {
				if !st.reachable {
					break
				}
				lbl := pendingLabel
				pendingLabel = ""
				switch s := stmt.(type) {
				case *ast.LabeledStmt:
					st = walkStmts([]ast.Stmt{s.Stmt}, st, s.Label.Name)
				case *ast.DeferStmt:
					if isDeferResidual(s) {
						st.deferred = true
					} else {
						st = evalNode(s.Call, st)
					}
				case *ast.ReturnStmt:
					for _, res := range s.Results {
						st = evalNode(res, st)
					}
					if st.dirty && !st.deferred {
						reportAt(s.Pos(), "returns after PollAt/PollerPollAtIndex without residual accounting")
					}
					st.reachable = false
				case *ast.BranchStmt:
					switch s.Tok {
					case token.BREAK:
						label := ""
						if s.Label != nil {
							label = s.Label.Name
						}
						if tgt := findTarget(label, false); tgt != nil {
							tgt.breakSt = joinState(tgt.breakSt, st)
						} else if st.dirty && !st.deferred {
							reportAt(s.Pos(), "breaks after PollAt/PollerPollAtIndex without residual accounting")
						}
						st.reachable = false
					case token.CONTINUE:
						label := ""
						if s.Label != nil {
							label = s.Label.Name
						}
						if tgt := findTarget(label, true); tgt != nil {
							tgt.contSt = joinState(tgt.contSt, st)
						} else if st.dirty && !st.deferred {
							reportAt(s.Pos(), "continues after PollAt/PollerPollAtIndex without residual accounting")
						}
						st.reachable = false
					case token.GOTO:
						if st.dirty && !st.deferred {
							reportAt(s.Pos(), "jumps via goto after PollAt/PollerPollAtIndex without residual accounting")
						}
						st.reachable = false
					case token.FALLTHROUGH:
						// Handled by SwitchStmt.
					}
				case *ast.BlockStmt:
					st = walkStmts(s.List, st, "")
				case *ast.IfStmt:
					st = evalNode(s.Init, st)
					st = evalNode(s.Cond, st)
					thenSt := walkStmts(s.Body.List, st, "")
					var elseSt pollAtState
					if s.Else != nil {
						elseSt = walkStmts([]ast.Stmt{s.Else}, st, "")
					} else {
						elseSt = st
						if st.dirty && isSmallThresholdGuard(p, s.Cond) && thenSt.reachable && !thenSt.dirty {
							elseSt.dirty = false
							elseSt.dirtyVar = nil
							elseSt.completedDirty = false
							elseSt.completedVar = nil
						}
					}
					st = joinState(thenSt, elseSt)
				case *ast.ForStmt:
					st = evalNode(s.Init, st)
					st = evalNode(s.Cond, st)
					infinite := s.Cond == nil
					inSt := st
					var exitSt pollAtState
					if !infinite {
						exitSt = st
					}
					loopCalledPollAtStack = append(loopCalledPollAtStack, false)
					for range 3 {
						tgt := &breakTarget{
							label:  lbl,
							isLoop: true,
						}
						targets = append(targets, tgt)
						bodyOut := walkStmts(s.Body.List, inSt, "")
						targets = targets[:len(targets)-1]
						contSt := joinState(bodyOut, tgt.contSt)
						contSt = evalNode(s.Post, contSt)
						contSt = evalNode(s.Cond, contSt)
						exitSt = joinState(exitSt, tgt.breakSt)
						if !infinite {
							exitSt = joinState(exitSt, contSt)
						}
						nextIn := joinState(inSt, contSt)
						if nextIn == inSt {
							break
						}
						inSt = nextIn
					}
					calledInLoop := loopCalledPollAtStack[len(loopCalledPollAtStack)-1]
					loopCalledPollAtStack = loopCalledPollAtStack[:len(loopCalledPollAtStack)-1]
					if calledInLoop && exitSt.dirty {
						exitSt.completedDirty = true
						if exitSt.dirtyVar != nil && !(exitSt.dirtyVar.Pos() >= s.Pos() && exitSt.dirtyVar.Pos() < s.End()) {
							exitSt.completedVar = exitSt.dirtyVar
						} else {
							exitSt.completedVar = nil
						}
					}
					st = exitSt
				case *ast.RangeStmt:
					st = evalNode(s.X, st)
					inSt := st
					exitSt := st
					loopCalledPollAtStack = append(loopCalledPollAtStack, false)
					for range 3 {
						tgt := &breakTarget{
							label:  lbl,
							isLoop: true,
						}
						targets = append(targets, tgt)
						bodyOut := walkStmts(s.Body.List, inSt, "")
						targets = targets[:len(targets)-1]
						contSt := joinState(bodyOut, tgt.contSt)
						exitSt = joinState(exitSt, tgt.breakSt)
						exitSt = joinState(exitSt, contSt)
						nextIn := joinState(inSt, contSt)
						if nextIn == inSt {
							break
						}
						inSt = nextIn
					}
					calledInLoop := loopCalledPollAtStack[len(loopCalledPollAtStack)-1]
					loopCalledPollAtStack = loopCalledPollAtStack[:len(loopCalledPollAtStack)-1]
					if calledInLoop && exitSt.dirty {
						exitSt.completedDirty = true
						if exitSt.dirtyVar != nil && !(exitSt.dirtyVar.Pos() >= s.Pos() && exitSt.dirtyVar.Pos() < s.End()) {
							exitSt.completedVar = exitSt.dirtyVar
						} else {
							exitSt.completedVar = nil
						}
					}
					st = exitSt
				case *ast.SwitchStmt:
					st = evalNode(s.Init, st)
					st = evalNode(s.Tag, st)
					tgt := &breakTarget{
						label:  lbl,
						isLoop: false,
					}
					targets = append(targets, tgt)
					var exitSt pollAtState
					hasDefault := false
					var fallSt pollAtState
					for _, cc := range s.Body.List {
						clause, ok := cc.(*ast.CaseClause)
						if !ok {
							continue
						}
						caseIn := st
						for _, expr := range clause.List {
							caseIn = evalNode(expr, caseIn)
						}
						if len(clause.List) == 0 {
							hasDefault = true
						}
						caseIn = joinState(caseIn, fallSt)
						fallSt = pollAtState{}
						hasFallthrough := len(clause.Body) > 0
						if hasFallthrough {
							br, ok := clause.Body[len(clause.Body)-1].(*ast.BranchStmt)
							hasFallthrough = ok && br.Tok == token.FALLTHROUGH
						}
						out := walkStmts(clause.Body, caseIn, "")
						if hasFallthrough {
							fallSt = out
						} else {
							exitSt = joinState(exitSt, out)
						}
					}
					targets = targets[:len(targets)-1]
					exitSt = joinState(exitSt, tgt.breakSt)
					if !hasDefault {
						exitSt = joinState(exitSt, st)
					}
					st = exitSt
				case *ast.TypeSwitchStmt:
					st = evalNode(s.Init, st)
					st = evalNode(s.Assign, st)
					tgt := &breakTarget{
						label:  lbl,
						isLoop: false,
					}
					targets = append(targets, tgt)
					var exitSt pollAtState
					hasDefault := false
					for _, cc := range s.Body.List {
						clause, ok := cc.(*ast.CaseClause)
						if !ok {
							continue
						}
						if len(clause.List) == 0 {
							hasDefault = true
						}
						out := walkStmts(clause.Body, st, "")
						exitSt = joinState(exitSt, out)
					}
					targets = targets[:len(targets)-1]
					exitSt = joinState(exitSt, tgt.breakSt)
					if !hasDefault {
						exitSt = joinState(exitSt, st)
					}
					st = exitSt
				case *ast.SelectStmt:
					tgt := &breakTarget{
						label:  lbl,
						isLoop: false,
					}
					targets = append(targets, tgt)
					var exitSt pollAtState
					for _, cc := range s.Body.List {
						clause, ok := cc.(*ast.CommClause)
						if !ok {
							continue
						}
						caseIn := evalNode(clause.Comm, st)
						out := walkStmts(clause.Body, caseIn, "")
						exitSt = joinState(exitSt, out)
					}
					targets = targets[:len(targets)-1]
					exitSt = joinState(exitSt, tgt.breakSt)
					st = exitSt
				default:
					st = evalNode(s, st)
					if isTerminatingExprStmt(s) {
						st.reachable = false
					}
				}
			}
			return st
		}

		out := walkStmts(body.List, pollAtState{reachable: true}, "")
		if out.reachable && out.dirty && !out.deferred {
			reportAt(body.Rbrace, "exits after PollAt/PollerPollAtIndex without residual accounting")
		}
		if reportedPos != token.NoPos {
			violations = append(violations, pollAtViolation{
				owner:  owner,
				reason: reportedReason,
				pos:    p.fset.Position(reportedPos),
			})
		}
	}

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isLoopPollingTargetPkg(p.path) {
			continue
		}
		onceOnly := collectOnceOnlyFuncs(p)
		for _, file := range p.files {
			if p.isValidationFile(file) || strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				if fn.Name.Name == "init" {
					continue
				}
				fobj, _ := p.info.Defs[fn.Name].(*types.Func)
				if fobj != nil && onceOnly[fobj] {
					continue
				}
				owner := shortOwner(p, fn)
				checkFuncBody(p, owner, fn.Body)
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && isSyncOnceCall(p, call) {
						return false
					}
					if lit, ok := n.(*ast.FuncLit); ok && lit.Body != nil {
						checkFuncBody(p, owner, lit.Body)
					}
					return true
				})
			}
		}
	}
	return violations
}

// TestPollAtResidualAccountingUnit verifies checkPollAtResidualAccounting on synthetic
// functions covering single-loop flushes, sequential loops, hot-path threshold-gated
// flushes, throwing exits, early returns, and multi-loop gaps.
func TestPollAtResidualAccountingUnit(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	type srcPkg struct {
		path string
		src  string
	}
	sources := []srcPkg{
		{
			path: modulePath + "/internal/poll",
			src: `package poll
type Poller interface { Poll() }
func Work(Poller, int) {}
`,
		},
		{
			path: modulePath,
			src: `package ekuma
type agent struct{}
type Agent = agent
func (*agent) PollAt(int64) {}
func (*agent) FinishPollAt(int64) {}
func (*agent) ChargeWork(int) {}
func (*agent) ThrowTypeError(string) {}

type Poller struct{}
func (*Poller) ChargeWork(int) {}
func PollerPollAtIndex(*Poller, int64) {}
func PollerFinishPollAt(*Poller, int64) {}

type Context struct{}
func (*Context) ChargeWork(int) {}

const fastLimit = 8

func GoodSingleLoop(ag *agent, n int64) int64 {
	for i := range n {
		ag.PollAt(i)
		if i == 5 {
			ag.FinishPollAt(i)
			return i
		}
	}
	ag.FinishPollAt(n)
	return n
}

func GoodTwoLoops(ag *agent, n, m int64) {
	for i := range n {
		ag.PollAt(i)
	}
	ag.FinishPollAt(n)
	for j := range m {
		ag.PollAt(j)
	}
	ag.FinishPollAt(m)
}

func GoodThresholdGate(ag *agent, n int64) int64 {
	var steps int64
	for steps = range n {
		ag.PollAt(steps)
		if steps == 3 {
			if steps > fastLimit {
				ag.FinishPollAt(steps)
			}
			return steps
		}
	}
	if steps >= fastLimit {
		ag.FinishPollAt(steps)
	}
	return steps
}

func GoodTwoLoopsSharedCounter(ag *agent, n, m int64) {
	var steps int64
	for range n {
		ag.PollAt(steps)
		steps++
	}
	for range m {
		ag.PollAt(steps)
		steps++
	}
	ag.FinishPollAt(steps)
}

func GoodNestedLoops(ag *agent, n, m int64) {
	for i := range n {
		ag.PollAt(i)
		for j := range m {
			ag.PollAt(j)
		}
		ag.FinishPollAt(m)
	}
	ag.FinishPollAt(n)
}

func GoodThrow(ag *agent, n int64) {
	for i := range n {
		ag.PollAt(i)
		if i == 5 {
			ag.ThrowTypeError("boom")
		}
	}
	ag.FinishPollAt(n)
}

func BadEarlyReturn(ag *agent, n int64) int64 {
	for i := range n {
		ag.PollAt(i)
		if i == 5 {
			return i
		}
	}
	ag.FinishPollAt(n)
	return n
}

func BadTwoLoopsFirstUnflushed(ag *agent, n, m int64) {
	for i := range n {
		ag.PollAt(i)
	}
	for j := range m {
		ag.PollAt(j)
	}
	ag.FinishPollAt(m)
}

func BadTwoLoopsSecondUnflushed(ag *agent, n, m int64) {
	for i := range n {
		ag.PollAt(i)
	}
	ag.FinishPollAt(n)
	for j := range m {
		ag.PollAt(j)
	}
}

func BadNestedInnerUnflushed(ag *agent, n, m int64) {
	for range n {
		for j := range m {
			ag.PollAt(j)
		}
	}
	ag.FinishPollAt(n)
}

func BadFallthrough(ag *agent, n int64) {
	for i := range n {
		ag.PollAt(i)
	}
}
`,
		},
		{
			path: modulePath + "/internal/builtin",
			src: `package builtin
import ekuma "github.com/hajimehoshi/ekuma"
func getAt(ag *ekuma.Agent, i int64) int64 {
	ag.PollAt(i)
	return i
}
func GoodWrapperOutsideLoop(ag *ekuma.Agent) int64 {
	return getAt(ag, 0)
}
func GoodWrapperLoopFlushed(ag *ekuma.Agent, n int64) int64 {
	var sum int64
	for i := range n {
		sum += getAt(ag, i)
	}
	ag.FinishPollAt(n)
	return sum
}
func BadWrapperLoopUnflushed(ag *ekuma.Agent, n int64) int64 {
	var sum int64
	for i := range n {
		sum += getAt(ag, i)
	}
	return sum
}
`,
		},
	}

	imported := mapImporter{}
	var pkgs []checkedPackage
	for _, sp := range sources {
		f, err := parser.ParseFile(fset, sp.path+".go", sp.src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", sp.path, err)
		}
		info := &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Instances:  map[*ast.Ident]types.Instance{},
		}
		cfg := types.Config{
			Importer: imported,
		}
		pkg, err := cfg.Check(sp.path, fset, []*ast.File{f}, info)
		if err != nil {
			t.Fatalf("typecheck %s: %v", sp.path, err)
		}
		imported[sp.path] = pkg
		pkgs = append(pkgs, checkedPackage{
			path:  sp.path,
			fset:  fset,
			files: []*ast.File{f},
			pkg:   pkg,
			info:  *info,
		})
	}

	prog := &program{
		pkgs:   pkgs,
		engine: pkgs,
	}
	prog.indexFuncs()
	violations := checkPollAtResidualAccounting(t, prog)
	got := map[string]bool{}
	for _, v := range violations {
		got[v.owner] = true
	}
	wantFail := []string{
		"ekuma.BadEarlyReturn",
		"ekuma.BadTwoLoopsFirstUnflushed",
		"ekuma.BadTwoLoopsSecondUnflushed",
		"ekuma.BadNestedInnerUnflushed",
		"ekuma.BadFallthrough",
		"builtin.BadWrapperLoopUnflushed",
	}
	for _, name := range wantFail {
		if !got[name] {
			t.Errorf("expected violation for %s, got none (violations: %+v)", name, violations)
		}
	}
	wantPass := []string{
		"ekuma.GoodSingleLoop",
		"ekuma.GoodTwoLoops",
		"ekuma.GoodTwoLoopsSharedCounter",
		"ekuma.GoodNestedLoops",
		"ekuma.GoodThresholdGate",
		"builtin.GoodWrapperOutsideLoop",
		"builtin.GoodWrapperLoopFlushed",
		"ekuma.GoodThrow",
	}
	for _, name := range wantPass {
		if got[name] {
			t.Errorf("unexpected violation for %s (violations: %+v)", name, violations)
		}
	}
}

// manualModuloPollAllowlist lists existing non-test functions that pace loops with a manual
// modulo or power-of-two bitmask against a poll interval constant without a residual accounting
// call in the same function. Prefer poll.Pacer + Flush for new code.
var manualModuloPollAllowlist = map[string]string{
	"runtime/collection.Table.Next": "single-step cursor advance; callers account for residual work via FinishPollAt or ChargeWork",
	"runtime/engine.agent.PollAt":   "PollAt primitive; callers enforced by TestPollAtResidualAccounting",
}

type manualModuloPollViolation struct {
	owner string
	expr  string
	pos   token.Position
}

// TestManualModuloPollAccounting rejects un-flushed manual modulo/bitmask poll counters
// (such as x%pollRunes, x%(poll.Interval), or x&(poll.Interval-1)) in functions that call
// Poll without residual work accounting (poll.Work, ChargeWork, FinishPollAt, or Flush),
// unless audited in manualModuloPollAllowlist.
func TestManualModuloPollAccounting(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		violations := checkManualModuloPollAccounting(t, prog)
		usedAllow := map[string]bool{}
		for _, v := range violations {
			if manualModuloPollAllowlist[v.owner] != "" {
				usedAllow[v.owner] = true
				continue
			}
			t.Errorf("%v: %s uses manual modulo poll %q without residual work accounting; use poll.Pacer with Flush", v.pos, v.owner, v.expr)
		}
		for _, name := range slices.Sorted(maps.Keys(manualModuloPollAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no manualModuloPollAllowlist entry", name)
			}
		}
	})
}

func checkManualModuloPollAccounting(t *testing.T, prog *program) []manualModuloPollViolation {
	t.Helper()

	const minManualPollPeriod = 1 << 6

	isLargeConstModulus := func(p *checkedPackage, expr ast.Expr) bool {
		v := p.info.Types[expr].Value
		if v == nil || v.Kind() != constant.Int {
			return false
		}
		k, ok := constant.Uint64Val(v)
		return ok && k >= minManualPollPeriod
	}

	isLargePowerOfTwoMask := func(p *checkedPackage, expr ast.Expr) bool {
		v := p.info.Types[expr].Value
		if v == nil || v.Kind() != constant.Int {
			return false
		}
		mask, ok := constant.Uint64Val(v)
		return ok && mask >= minManualPollPeriod-1 && mask != ^uint64(0) && (mask&(mask+1)) == 0
	}

	isManualModuloExpr := func(p *checkedPackage, expr *ast.BinaryExpr) bool {
		if expr.Op == token.REM && isLargeConstModulus(p, expr.Y) {
			return true
		}
		if expr.Op == token.AND && (isLargePowerOfTwoMask(p, expr.Y) || isLargePowerOfTwoMask(p, expr.X)) {
			return true
		}
		return false
	}

	isResidualCall := func(call *ast.CallExpr) bool {
		var name string
		switch fun := ast.Unparen(call.Fun).(type) {
		case *ast.Ident:
			name = fun.Name
		case *ast.SelectorExpr:
			name = fun.Sel.Name
		case *ast.IndexExpr:
			if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
				name = sel.Sel.Name
			} else if id, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
				name = id.Name
			}
		case *ast.IndexListExpr:
			if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
				name = sel.Sel.Name
			} else if id, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
				name = id.Name
			}
		}
		switch name {
		case "Work", "ChargeWork", "FinishPollAt", "PollerFinishPollAt":
			return true
		}
		return false
	}

	isPollCall := func(call *ast.CallExpr) bool {
		switch fun := ast.Unparen(call.Fun).(type) {
		case *ast.Ident:
			return fun.Name == "callPoll"
		case *ast.SelectorExpr:
			return fun.Sel.Name == "Poll" || fun.Sel.Name == "poll" || fun.Sel.Name == "callPoll"
		}
		return false
	}

	findManualModuloExpr := func(p *checkedPackage, cond ast.Expr) (token.Pos, string) {
		var modPos token.Pos
		var modExpr string
		ast.Inspect(cond, func(n ast.Node) bool {
			if modPos != token.NoPos {
				return false
			}
			if _, ok := n.(*ast.FuncLit); ok {
				return false
			}
			if bin, ok := n.(*ast.BinaryExpr); ok && isManualModuloExpr(p, bin) {
				modPos = bin.Pos()
				modExpr = types.ExprString(bin)
				return false
			}
			return true
		})
		return modPos, modExpr
	}

	isNilCheck := func(cond ast.Expr) bool {
		bin, ok := ast.Unparen(cond).(*ast.BinaryExpr)
		if !ok || bin.Op != token.NEQ {
			return false
		}
		if id, ok := ast.Unparen(bin.Y).(*ast.Ident); ok && id.Name == "nil" {
			return true
		}
		if id, ok := ast.Unparen(bin.X).(*ast.Ident); ok && id.Name == "nil" {
			return true
		}
		return false
	}

	hasDirectPollCall := func(body *ast.BlockStmt) bool {
		found := false
		ast.Inspect(body, func(n ast.Node) bool {
			if found {
				return false
			}
			switch x := n.(type) {
			case *ast.FuncLit, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
				return false
			case *ast.IfStmt:
				if !isNilCheck(x.Cond) {
					return false
				}
			case *ast.CallExpr:
				if isPollCall(x) {
					found = true
					return false
				}
			}
			return true
		})
		return found
	}

	var violations []manualModuloPollViolation

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isLoopPollingTargetPkg(p.path) {
			continue
		}
		onceOnly := collectOnceOnlyFuncs(p)
		for _, file := range p.files {
			if p.isValidationFile(file) || strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				if fn.Name.Name == "init" {
					continue
				}
				fobj, _ := p.info.Defs[fn.Name].(*types.Func)
				if fobj != nil && onceOnly[fobj] {
					continue
				}
				var modPos token.Pos
				var modExpr string
				hasResidual := false
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					switch x := n.(type) {
					case *ast.IfStmt:
						if modPos == token.NoPos {
							if pos, expr := findManualModuloExpr(p, x.Cond); pos != token.NoPos && hasDirectPollCall(x.Body) {
								modPos = pos
								modExpr = expr
							}
						}
					case *ast.CallExpr:
						if isResidualCall(x) {
							hasResidual = true
						}
					}
					return true
				})
				if modPos != token.NoPos && !hasResidual {
					violations = append(violations, manualModuloPollViolation{
						owner: shortOwner(p, fn),
						expr:  modExpr,
						pos:   p.fset.Position(modPos),
					})
				}
			}
		}
	}
	return violations
}

// TestManualModuloPollAccountingUnit verifies checkManualModuloPollAccounting on synthetic
// functions with manual modulo/bitmask poll counters.
func TestManualModuloPollAccountingUnit(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	type srcPkg struct {
		path string
		src  string
	}
	sources := []srcPkg{
		{
			path: modulePath + "/internal/poll",
			src: `package poll
type Poller interface { Poll() }
type Pacer struct{}
func (*Pacer) Flush(Poller) {}
const Interval = 1 << 16
func Work(Poller, int) {}
func MakeSlice[T any](Poller, int) []T { return make([]T, 0) }
`,
		},
		{
			path: modulePath,
			src: `package ekuma
import "github.com/hajimehoshi/ekuma/internal/poll"

const pollRunes = 1 << 14
const smallCadence = 1 << 10
const pollBlocks = 256

func BadModulo(p poll.Poller, s string) {
	var k int
	for range s {
		if k++; k%pollRunes == 0 {
			p.Poll()
		}
	}
}

func BadMask(p poll.Poller, n int) {
	for i := range n {
		if i&(poll.Interval-1) == 0 {
			p.Poll()
		}
	}
}

func BadSmallConst(p poll.Poller, n int) {
	for i := range n {
		if i > 0 && i&(smallCadence-1) == 0 {
			p.Poll()
		}
	}
}

func BadHexMask(p poll.Poller, n int) {
	for i := range n {
		if i&0x3ff == 0 && i > 0 {
			p.Poll()
		}
	}
}

func BadLiteralShift(p poll.Poller, n int) {
	for i := range n {
		if i%(1<<20) == 0 && i > 0 {
			p.Poll()
		}
	}
}

func BadWithMakeSlice(p poll.Poller, n int) []int {
	out := poll.MakeSlice[int](p, n)
	for i := range n {
		if i%pollRunes == 0 && i > 0 {
			p.Poll()
		}
	}
	return out
}

func BadWithOtherPacerFlush(p poll.Poller, n int) {
	var other poll.Pacer
	defer other.Flush(p)
	for i := range n {
		if i%pollRunes == 0 && i > 0 {
			p.Poll()
		}
	}
}

func BadSmallBlocks(p poll.Poller, n int) {
	for i := range n {
		if i%pollBlocks == 0 {
			p.Poll()
		}
	}
}

func GoodWithWork(p poll.Poller, s string) {
	var k int
	for range s {
		if k++; k%pollRunes == 0 {
			p.Poll()
		}
	}
	poll.Work(p, k)
}
`,
		},
	}

	imported := mapImporter{}
	var pkgs []checkedPackage
	for _, sp := range sources {
		f, err := parser.ParseFile(fset, sp.path+".go", sp.src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", sp.path, err)
		}
		info := &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Instances:  map[*ast.Ident]types.Instance{},
		}
		cfg := types.Config{
			Importer: imported,
		}
		pkg, err := cfg.Check(sp.path, fset, []*ast.File{f}, info)
		if err != nil {
			t.Fatalf("typecheck %s: %v", sp.path, err)
		}
		imported[sp.path] = pkg
		pkgs = append(pkgs, checkedPackage{
			path:  sp.path,
			fset:  fset,
			files: []*ast.File{f},
			pkg:   pkg,
			info:  *info,
		})
	}

	prog := &program{pkgs: pkgs}
	violations := checkManualModuloPollAccounting(t, prog)
	got := map[string]bool{}
	for _, v := range violations {
		got[v.owner] = true
	}
	for _, name := range []string{
		"ekuma.BadModulo",
		"ekuma.BadMask",
		"ekuma.BadSmallConst",
		"ekuma.BadHexMask",
		"ekuma.BadLiteralShift",
		"ekuma.BadWithMakeSlice",
		"ekuma.BadWithOtherPacerFlush",
		"ekuma.BadSmallBlocks",
	} {
		if !got[name] {
			t.Errorf("expected violation for %s, got none (violations: %+v)", name, violations)
		}
	}
	if got["ekuma.GoodWithWork"] {
		t.Errorf("unexpected violation for ekuma.GoodWithWork (violations: %+v)", violations)
	}
}

// manualSubtractionPollAllowlist lists non-test functions that pace a loop with a local
// subtraction counter (idx - lastPoll >= threshold) without referencing lastPoll in a
// residual accounting call, because their total work is pre-charged before the loop.
var manualSubtractionPollAllowlist = map[string]string{
	"runtime/internal/heap.RealmJoinStrings": "total output bytes and element count pre-charged via b.Grow and ChargeWork before the loop",
}

type manualSubtractionPollViolation struct {
	owner string
	expr  string
	pos   token.Position
}

// TestManualSubtractionPollAccounting rejects un-flushed subtraction-based poll counters
// (such as pos - lastPoll >= pollBytes) guarding a poll call when lastPoll is a local variable
// without residual work accounting (or a struct field whose owning struct has no residual flush
// in its package), unless audited in manualSubtractionPollAllowlist.
func TestManualSubtractionPollAccounting(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		violations := checkManualSubtractionPollAccounting(t, prog)
		usedAllow := map[string]bool{}
		for _, v := range violations {
			if manualSubtractionPollAllowlist[v.owner] != "" {
				usedAllow[v.owner] = true
				continue
			}
			t.Errorf("%v: %s uses manual subtraction poll %q without residual work accounting; charge residual work on exit or use poll.Pacer with Flush", v.pos, v.owner, v.expr)
		}
		for _, name := range slices.Sorted(maps.Keys(manualSubtractionPollAllowlist)) {
			if !usedAllow[name] {
				t.Errorf("%s needs no manualSubtractionPollAllowlist entry", name)
			}
		}
	})
}

func checkManualSubtractionPollAccounting(t *testing.T, prog *program) []manualSubtractionPollViolation {
	t.Helper()

	isResidualCall := func(call *ast.CallExpr) bool {
		var name string
		switch fun := ast.Unparen(call.Fun).(type) {
		case *ast.Ident:
			name = fun.Name
		case *ast.SelectorExpr:
			name = fun.Sel.Name
		case *ast.IndexExpr:
			if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
				name = sel.Sel.Name
			} else if id, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
				name = id.Name
			}
		case *ast.IndexListExpr:
			if sel, ok := ast.Unparen(fun.X).(*ast.SelectorExpr); ok {
				name = sel.Sel.Name
			} else if id, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
				name = id.Name
			}
		}
		switch name {
		case "Work", "ChargeWork", "PollerChargeAlloc", "FinishPollAt", "PollerFinishPollAt", "Steps", "Flush":
			return true
		}
		return false
	}

	isPollCall := func(call *ast.CallExpr) bool {
		switch fun := ast.Unparen(call.Fun).(type) {
		case *ast.Ident:
			return fun.Name == "callPoll"
		case *ast.SelectorExpr:
			return fun.Sel.Name == "Poll" || fun.Sel.Name == "poll" || fun.Sel.Name == "callPoll"
		}
		return false
	}

	isNilCheck := func(cond ast.Expr) bool {
		bin, ok := ast.Unparen(cond).(*ast.BinaryExpr)
		if !ok || bin.Op != token.NEQ {
			return false
		}
		if id, ok := ast.Unparen(bin.Y).(*ast.Ident); ok && id.Name == "nil" {
			return true
		}
		if id, ok := ast.Unparen(bin.X).(*ast.Ident); ok && id.Name == "nil" {
			return true
		}
		return false
	}

	hasDirectPollCall := func(body *ast.BlockStmt) bool {
		found := false
		ast.Inspect(body, func(n ast.Node) bool {
			if found {
				return false
			}
			switch x := n.(type) {
			case *ast.FuncLit, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
				return false
			case *ast.IfStmt:
				if !isNilCheck(x.Cond) {
					return false
				}
			case *ast.CallExpr:
				if isPollCall(x) {
					found = true
					return false
				}
			}
			return true
		})
		return found
	}

	type subSite struct {
		pos        token.Pos
		expr       string
		subtrahend ast.Expr
		ifStmt     *ast.IfStmt
	}

	findSubtractionSites := func(ifStmt *ast.IfStmt) []subSite {
		var sites []subSite
		ast.Inspect(ifStmt.Cond, func(n ast.Node) bool {
			if _, ok := n.(*ast.FuncLit); ok {
				return false
			}
			bin, ok := n.(*ast.BinaryExpr)
			if !ok {
				return true
			}
			var sub *ast.BinaryExpr
			switch bin.Op {
			case token.GEQ, token.GTR:
				if lhs, ok := ast.Unparen(bin.X).(*ast.BinaryExpr); ok && lhs.Op == token.SUB {
					sub = lhs
				}
			case token.LEQ, token.LSS:
				if rhs, ok := ast.Unparen(bin.Y).(*ast.BinaryExpr); ok && rhs.Op == token.SUB {
					sub = rhs
				}
			}
			if sub != nil {
				sites = append(sites, subSite{
					pos:        bin.Pos(),
					expr:       types.ExprString(bin),
					subtrahend: ast.Unparen(sub.Y),
					ifStmt:     ifStmt,
				})
				return false
			}
			return true
		})
		return sites
	}

	namedStructType := func(t types.Type) *types.Named {
		if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
			t = ptr.Elem()
		}
		if named, ok := types.Unalias(t).(*types.Named); ok {
			if _, ok := named.Underlying().(*types.Struct); ok {
				return named
			}
		}
		return nil
	}

	var violations []manualSubtractionPollViolation

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isLoopPollingTargetPkg(p.path) {
			continue
		}
		onceOnly := collectOnceOnlyFuncs(p)

		// Collect struct types that have at least one function or method in this package
		// referencing the struct type and calling a residual accounting helper.
		flushedStructs := map[*types.Named]bool{}
		for _, file := range p.files {
			if p.isValidationFile(file) || strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				hasResidual := false
				var referenced []*types.Named
				if fn.Recv != nil {
					for _, field := range fn.Recv.List {
						if named := namedStructType(p.info.TypeOf(field.Type)); named != nil {
							referenced = append(referenced, named)
						}
					}
				}
				if fn.Type.Params != nil {
					for _, field := range fn.Type.Params.List {
						if named := namedStructType(p.info.TypeOf(field.Type)); named != nil {
							referenced = append(referenced, named)
						}
					}
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					switch x := n.(type) {
					case *ast.CallExpr:
						if isResidualCall(x) {
							hasResidual = true
						}
					case *ast.Ident:
						if obj := p.info.ObjectOf(x); obj != nil {
							if v, ok := obj.(*types.Var); ok {
								if named := namedStructType(v.Type()); named != nil {
									referenced = append(referenced, named)
								}
							}
						}
					}
					return true
				})
				if hasResidual {
					for _, named := range referenced {
						flushedStructs[named] = true
					}
				}
			}
		}

		for _, file := range p.files {
			if p.isValidationFile(file) || strings.HasSuffix(p.fset.Position(file.Pos()).Filename, "_validate.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || isDebugOrValidateFunc(p, file, fn) {
					continue
				}
				if fn.Name.Name == "init" {
					continue
				}
				fobj, _ := p.info.Defs[fn.Name].(*types.Func)
				if fobj != nil && onceOnly[fobj] {
					continue
				}

				paramVars := map[*types.Var]bool{}
				if fobj != nil {
					if sig, ok := fobj.Type().(*types.Signature); ok {
						for v := range sig.Params().Variables() {
							paramVars[v] = true
						}
					}
				}

				var sites []subSite
				pollIfs := map[*ast.IfStmt]bool{}
				hasResidual := false
				returnedVars := map[*types.Var]bool{}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					switch x := n.(type) {
					case *ast.IfStmt:
						if hasDirectPollCall(x.Body) {
							if found := findSubtractionSites(x); len(found) > 0 {
								pollIfs[x] = true
								sites = append(sites, found...)
							}
						}
					case *ast.CallExpr:
						if isResidualCall(x) {
							hasResidual = true
						}
					case *ast.ReturnStmt:
						for _, res := range x.Results {
							ast.Inspect(res, func(rn ast.Node) bool {
								if id, ok := rn.(*ast.Ident); ok {
									if v, ok := p.info.Uses[id].(*types.Var); ok {
										returnedVars[v] = true
									}
								}
								return true
							})
						}
					}
					return true
				})
				if len(sites) == 0 {
					continue
				}

				// Track which local variables are read outside the poll-guarding if statements
				// (for example, in a residual subtraction `rem := pos - lastPoll`).
				usedOutsidePollIf := map[*types.Var]bool{}
				var walkOutside func(ast.Node)
				walkOutside = func(n ast.Node) {
					if n == nil {
						return
					}
					if ifStmt, ok := n.(*ast.IfStmt); ok && pollIfs[ifStmt] {
						walkOutside(ifStmt.Init)
						walkOutside(ifStmt.Else)
						return
					}
					if assign, ok := n.(*ast.AssignStmt); ok {
						for _, rhs := range assign.Rhs {
							walkOutside(rhs)
						}
						return
					}
					if id, ok := n.(*ast.Ident); ok {
						if v, ok := p.info.Uses[id].(*types.Var); ok {
							usedOutsidePollIf[v] = true
						}
						return
					}
					ast.Inspect(n, func(child ast.Node) bool {
						if child == n {
							return true
						}
						walkOutside(child)
						return false
					})
				}
				walkOutside(fn.Body)

				isAssignedIn := func(body *ast.BlockStmt, target *types.Var) bool {
					assigned := false
					ast.Inspect(body, func(n ast.Node) bool {
						if assigned {
							return false
						}
						switch stmt := n.(type) {
						case *ast.AssignStmt:
							for _, lhs := range stmt.Lhs {
								if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
									if v, ok := p.info.Uses[id].(*types.Var); ok && v == target {
										assigned = true
										return false
									}
								}
							}
						case *ast.IncDecStmt:
							if id, ok := ast.Unparen(stmt.X).(*ast.Ident); ok {
								if v, ok := p.info.Uses[id].(*types.Var); ok && v == target {
									assigned = true
									return false
								}
							}
						}
						return true
					})
					return assigned
				}

				reported := map[types.Object]bool{}
				for _, site := range sites {
					switch sub := site.subtrahend.(type) {
					case *ast.Ident:
						v, ok := p.info.Uses[sub].(*types.Var)
						if !ok || reported[v] {
							continue
						}
						if !isAssignedIn(site.ifStmt.Body, v) {
							// One-shot remaining-length or size check, not a loop-carried lastPoll counter.
							continue
						}
						if paramVars[v] && returnedVars[v] {
							// Threaded helper returning updated lastPoll to caller.
							continue
						}
						if hasResidual && usedOutsidePollIf[v] {
							continue
						}
						reported[v] = true
						violations = append(violations, manualSubtractionPollViolation{
							owner: shortOwner(p, fn),
							expr:  site.expr,
							pos:   p.fset.Position(site.pos),
						})
					case *ast.SelectorExpr:
						sel := p.info.Selections[sub]
						if sel == nil || sel.Kind() != types.FieldVal {
							continue
						}
						named := namedStructType(sel.Recv())
						if named == nil || flushedStructs[named] || reported[sel.Obj()] {
							continue
						}
						reported[sel.Obj()] = true
						violations = append(violations, manualSubtractionPollViolation{
							owner: shortOwner(p, fn),
							expr:  site.expr,
							pos:   p.fset.Position(site.pos),
						})
					}
				}
			}
		}
	}
	return violations
}

// TestManualSubtractionPollAccountingUnit verifies checkManualSubtractionPollAccounting on
// synthetic functions with subtraction-based poll counters.
func TestManualSubtractionPollAccountingUnit(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	type srcPkg struct {
		path string
		src  string
	}
	sources := []srcPkg{
		{
			path: modulePath + "/internal/poll",
			src: `package poll
type Poller interface { Poll() }
type Pacer struct{}
func (*Pacer) Steps(Poller, int) {}
func (*Pacer) Flush(Poller) {}
const Interval = 1 << 16
const WorkThreshold = 1 << 10
func Work(Poller, int) {}
`,
		},
		{
			path: modulePath,
			src: `package ekuma
import "github.com/hajimehoshi/ekuma/internal/poll"

const pollBytes = 1 << 16

func BadLocalSubtraction(p poll.Poller, s string) {
	var lastPoll int
	for i := 0; i < len(s); i++ {
		if i-lastPoll >= pollBytes {
			p.Poll()
			lastPoll = i
		}
	}
}

func BadSecondLoopUnflushed(p poll.Poller, s string) {
	var pacer poll.Pacer
	defer pacer.Flush(p)
	var lastPoll int
	pos := 0
	for pos < len(s) && s[pos] == ' ' {
		if pos-lastPoll >= pollBytes {
			p.Poll()
			lastPoll = pos
		}
		pos++
	}
	if rem := pos - lastPoll; rem >= poll.WorkThreshold {
		pacer.Steps(p, rem)
	}
	idLastPoll := pos
	for pos < len(s) {
		if pos-idLastPoll >= pollBytes {
			p.Poll()
			idLastPoll = pos
		}
		pos++
	}
}

type unflushedScanner struct {
	lastPoll int
}

func (u *unflushedScanner) BadStructFieldNoFlush(p poll.Poller, s string) {
	for i := 0; i < len(s); i++ {
		if i-u.lastPoll >= pollBytes {
			p.Poll()
			u.lastPoll = i
		}
	}
}

func GoodLocalWithWork(p poll.Poller, s string) {
	var lastPoll int
	for i := 0; i < len(s); i++ {
		if i-lastPoll >= pollBytes {
			p.Poll()
			lastPoll = i
		}
	}
	if rem := len(s) - lastPoll; rem >= poll.WorkThreshold {
		poll.Work(p, rem)
	}
}

func GoodLocalWithPacerSteps(p poll.Poller, s string) {
	var pacer poll.Pacer
	defer pacer.Flush(p)
	var lastPoll int
	for i := 0; i < len(s); i++ {
		if i-lastPoll >= pollBytes {
			p.Poll()
			lastPoll = i
		}
	}
	if rem := len(s) - lastPoll; rem >= poll.WorkThreshold {
		pacer.Steps(p, rem)
	}
}

func GoodThreadedParam(p poll.Poller, s string, pos, lastPoll int) (int, int) {
	for pos < len(s) {
		if pos-lastPoll >= pollBytes {
			p.Poll()
			lastPoll = pos
		}
		pos++
	}
	return pos, lastPoll
}

type flushedScanner struct {
	lastPoll int
	pos      int
}

func (f *flushedScanner) GoodStructFieldWithFlush(p poll.Poller, s string) {
	for f.pos < len(s) {
		if f.pos-f.lastPoll >= pollBytes {
			p.Poll()
			f.lastPoll = f.pos
		}
		f.pos++
	}
}

func flushScanner(p poll.Poller, f *flushedScanner) {
	if rem := f.pos - f.lastPoll; rem >= poll.WorkThreshold {
		poll.Work(p, rem)
	}
}
`,
		},
	}

	imported := mapImporter{}
	var pkgs []checkedPackage
	for _, sp := range sources {
		f, err := parser.ParseFile(fset, sp.path+".go", sp.src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", sp.path, err)
		}
		info := &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Instances:  map[*ast.Ident]types.Instance{},
		}
		cfg := types.Config{
			Importer: imported,
		}
		pkg, err := cfg.Check(sp.path, fset, []*ast.File{f}, info)
		if err != nil {
			t.Fatalf("typecheck %s: %v", sp.path, err)
		}
		imported[sp.path] = pkg
		pkgs = append(pkgs, checkedPackage{
			path:  sp.path,
			fset:  fset,
			files: []*ast.File{f},
			pkg:   pkg,
			info:  *info,
		})
	}

	prog := &program{pkgs: pkgs}
	violations := checkManualSubtractionPollAccounting(t, prog)
	got := map[string]bool{}
	for _, v := range violations {
		got[v.owner] = true
	}
	for _, name := range []string{
		"ekuma.BadLocalSubtraction",
		"ekuma.BadSecondLoopUnflushed",
		"ekuma.unflushedScanner.BadStructFieldNoFlush",
	} {
		if !got[name] {
			t.Errorf("expected violation for %s, got none (violations: %+v)", name, violations)
		}
	}
	for _, name := range []string{
		"ekuma.GoodLocalWithWork",
		"ekuma.GoodLocalWithPacerSteps",
		"ekuma.GoodThreadedParam",
		"ekuma.flushedScanner.GoodStructFieldWithFlush",
	} {
		if got[name] {
			t.Errorf("unexpected violation for %s (violations: %+v)", name, violations)
		}
	}
}

type deferPollViolation struct {
	pos   token.Position
	owner string
	chain []string
}

// TestDeferNoPollInReentrantFuncs ensures that defer statements inside functions capable of
// executing JavaScript or host callbacks do not call polling or pacer-flushing helpers. Polling
// inside a defer during panic unwind under a canceled context panics with *InterruptSignal and
// masks the active host panic or JavaScript exception.
func TestDeferNoPollInReentrantFuncs(t *testing.T) {
	t.Parallel()
	checkAllPrograms(t, func(t *testing.T, prog *program) {
		for _, v := range checkDeferNoPollInReentrantFuncs(t, prog) {
			t.Errorf("%v: %s defer reaches poll primitive: %s", v.pos, v.owner, strings.Join(v.chain, " > "))
		}
	})
}

func checkDeferNoPollInReentrantFuncs(t *testing.T, prog *program) []deferPollViolation {
	t.Helper()

	var noopTypeObj types.Object
	pollRoots := map[*types.Func]string{}
	reentrantRoots := map[*types.Func]bool{}

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if p.path == modulePath+"/internal/poll" {
			if tn, ok := p.pkg.Scope().Lookup("Noop").(*types.TypeName); ok {
				noopTypeObj = tn
			}
			for _, name := range []string{
				"Flush", "Work", "Step", "Steps",
				"Copy", "CopyString", "Clear",
				"MakeSlice", "MakeSliceCap", "MakeMap",
				"Append", "AppendSlice", "AppendString",
				"ShrinkSlice", "ShrinkMap", "ShrinkMapMode",
				"BeforeAllocFor", "BeforeAllocBytes",
				"Ranges", "SortFunc",
			} {
				if fn, ok := p.pkg.Scope().Lookup(name).(*types.Func); ok {
					pollRoots[fn.Origin()] = "poll." + name
				}
			}
			for _, typeName := range []string{"Poller", "Mode"} {
				if tn, ok := p.pkg.Scope().Lookup(typeName).(*types.TypeName); ok {
					if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
						for m := range iface.Methods() {
							if m.Name() == "Poll" {
								pollRoots[m.Origin()] = "poll." + typeName + ".Poll"
							}
						}
					}
				}
			}
			if tn, ok := p.pkg.Scope().Lookup("Pacer").(*types.TypeName); ok {
				if named, ok := tn.Type().(*types.Named); ok {
					for m := range named.Methods() {
						switch m.Name() {
						case "Step", "Steps", "Flush":
							pollRoots[m.Origin()] = "poll.Pacer." + m.Name()
						}
					}
				}
			}
		}

		// Collect runtime polling and reentrant primitives across engine and heap packages.
		for _, name := range p.pkg.Scope().Names() {
			obj := p.pkg.Scope().Lookup(name)
			if fn, ok := obj.(*types.Func); ok {
				switch name {
				case "PollerPollAtIndex", "PollerFinishPollAt", "PollerRaise":
					pollRoots[fn.Origin()] = name
				}
			}
			tn, ok := obj.(*types.TypeName)
			if !ok {
				continue
			}
			named, ok := tn.Type().(*types.Named)
			if !ok {
				continue
			}
			for m := range named.Methods() {
				key := name + "." + m.Name()
				switch key {
				case "Poller.Poll", "Poller.ChargeAlloc", "Poller.ChargeWork",
					"agent.Poll", "agent.ChargeAlloc", "agent.ChargeWork",
					"agent.PollAt", "agent.FinishPollAt", "agent.PollStep":
					pollRoots[m.Origin()] = key
				case "ExecutionContext.runFrame", "ExecutionContext.callNative",
					"ExecutionContext.invokeNative", "agent.exec", "agent.execFast":
					reentrantRoots[m.Origin()] = true
				}
			}
		}
	}

	isNoopInstance := func(p *checkedPackage, id *ast.Ident) bool {
		if noopTypeObj == nil || id == nil {
			return false
		}
		inst, ok := p.info.Instances[id]
		if !ok || inst.TypeArgs == nil {
			return false
		}
		for t := range inst.TypeArgs.Types() {
			if named, ok := types.Unalias(t).(*types.Named); ok && named.Obj() == noopTypeObj {
				return true
			}
		}
		return false
	}

	calleeIdent := func(expr ast.Expr) *ast.Ident {
		switch fun := ast.Unparen(expr).(type) {
		case *ast.Ident:
			return fun
		case *ast.SelectorExpr:
			return fun.Sel
		case *ast.IndexExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		case *ast.IndexListExpr:
			switch x := ast.Unparen(fun.X).(type) {
			case *ast.Ident:
				return x
			case *ast.SelectorExpr:
				return x.Sel
			}
		}
		return nil
	}

	resolveCall := func(p *checkedPackage, call *ast.CallExpr) *types.Func {
		id := calleeIdent(call.Fun)
		if id == nil || isNoopInstance(p, id) {
			return nil
		}
		if fn, ok := used(p.info.Uses[id]).(*types.Func); ok {
			return fn.Origin()
		}
		return nil
	}

	// Collect direct callees of a function body. When includeDefers is false, defer statements
	// are skipped. Nested function literals are not traversed unless immediately called.
	collectCallees := func(p *checkedPackage, body *ast.BlockStmt, includeDefers bool) []*types.Func {
		var out []*types.Func
		seen := map[*types.Func]bool{}
		add := func(fn *types.Func) {
			if fn != nil && !seen[fn] {
				seen[fn] = true
				out = append(out, fn)
			}
		}
		var walk func(n ast.Node)
		walk = func(n ast.Node) {
			if n == nil {
				return
			}
			ast.Inspect(n, func(cur ast.Node) bool {
				switch cur := cur.(type) {
				case *ast.FuncLit:
					return false
				case *ast.DeferStmt:
					if !includeDefers {
						return false
					}
					if lit, ok := ast.Unparen(cur.Call.Fun).(*ast.FuncLit); ok {
						walk(lit.Body)
						for _, arg := range cur.Call.Args {
							walk(arg)
						}
						return false
					}
					add(resolveCall(p, cur.Call))
					return true
				case *ast.CallExpr:
					if lit, ok := ast.Unparen(cur.Fun).(*ast.FuncLit); ok {
						walk(lit.Body)
						for _, arg := range cur.Args {
							walk(arg)
						}
						return false
					}
					add(resolveCall(p, cur))
				}
				return true
			})
		}
		walk(body)
		return out
	}

	// Build call graphs over all functions in target packages.
	allCallees := map[*types.Func][]*types.Func{}
	bodyCallees := map[*types.Func][]*types.Func{}
	funcNames := map[*types.Func]string{}

	type deferSite struct {
		pkg     *checkedPackage
		owner   string
		body    *ast.BlockStmt
		defers  []*ast.DeferStmt
		funcObj *types.Func
	}
	var sites []deferSite

	for i := range prog.pkgs {
		p := &prog.pkgs[i]
		if !isLoopPollingTargetPkg(p.path) {
			continue
		}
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
				orig := fobj.Origin()
				owner := shortOwner(p, fn)
				funcNames[orig] = owner
				allCallees[orig] = collectCallees(p, fn.Body, true)
				bodyCallees[orig] = collectCallees(p, fn.Body, false)

				// Collect defer statements belonging directly to fn and to each nested FuncLit.
				var topDefers []*ast.DeferStmt
				var walkScope func(body *ast.BlockStmt, ownerName string, fo *types.Func)
				walkScope = func(body *ast.BlockStmt, ownerName string, fo *types.Func) {
					var localDefers []*ast.DeferStmt
					ast.Inspect(body, func(cur ast.Node) bool {
						switch cur := cur.(type) {
						case *ast.FuncLit:
							walkScope(cur.Body, ownerName, nil)
							return false
						case *ast.DeferStmt:
							localDefers = append(localDefers, cur)
							// Also check any defer statements inside a deferred FuncLit.
							if lit, ok := ast.Unparen(cur.Call.Fun).(*ast.FuncLit); ok {
								walkScope(lit.Body, ownerName, nil)
							}
							return false
						}
						return true
					})
					if len(localDefers) > 0 {
						if fo != nil {
							topDefers = localDefers
						} else {
							sites = append(sites, deferSite{
								pkg:    p,
								owner:  ownerName,
								body:   body,
								defers: localDefers,
							})
						}
					}
				}
				walkScope(fn.Body, owner, orig)
				if len(topDefers) > 0 {
					sites = append(sites, deferSite{
						pkg:     p,
						owner:   owner,
						body:    fn.Body,
						defers:  topDefers,
						funcObj: orig,
					})
				}
			}
		}
	}

	// Fixed-point reachability for polling (through allCallees) and reentrancy (through bodyCallees).
	pollNext := map[*types.Func]*types.Func{}
	canPoll := map[*types.Func]bool{}
	for fn := range pollRoots {
		canPoll[fn] = true
	}
	for changed := true; changed; {
		changed = false
		for fn, callees := range allCallees {
			if canPoll[fn] {
				continue
			}
			for _, callee := range callees {
				if canPoll[callee] {
					canPoll[fn] = true
					pollNext[fn] = callee
					changed = true
					break
				}
			}
		}
	}

	canReenter := map[*types.Func]bool{}
	for fn := range reentrantRoots {
		canReenter[fn] = true
	}
	for changed := true; changed; {
		changed = false
		for fn, callees := range bodyCallees {
			if canReenter[fn] {
				continue
			}
			for _, callee := range callees {
				if canReenter[callee] {
					canReenter[fn] = true
					changed = true
					break
				}
			}
		}
	}

	buildPollChain := func(start *types.Func) []string {
		var chain []string
		seen := map[*types.Func]bool{}
		for cur := start; cur != nil && !seen[cur]; cur = pollNext[cur] {
			seen[cur] = true
			if name, ok := pollRoots[cur]; ok {
				chain = append(chain, name)
				break
			}
			if name, ok := funcNames[cur]; ok {
				chain = append(chain, name)
			} else {
				chain = append(chain, cur.Name())
			}
		}
		return chain
	}

	var violations []deferPollViolation
	for _, s := range sites {
		reentrant := false
		if s.funcObj != nil {
			reentrant = canReenter[s.funcObj]
		} else {
			for _, callee := range collectCallees(s.pkg, s.body, false) {
				if canReenter[callee] {
					reentrant = true
					break
				}
			}
		}
		if !reentrant {
			continue
		}
		for _, ds := range s.defers {
			var deferCallees []*types.Func
			if lit, ok := ast.Unparen(ds.Call.Fun).(*ast.FuncLit); ok {
				deferCallees = collectCallees(s.pkg, lit.Body, true)
			} else if callee := resolveCall(s.pkg, ds.Call); callee != nil {
				deferCallees = []*types.Func{callee}
			}
			for _, callee := range deferCallees {
				if canPoll[callee] {
					violations = append(violations, deferPollViolation{
						pos:   s.pkg.fset.Position(ds.Pos()),
						owner: s.owner,
						chain: buildPollChain(callee),
					})
					break
				}
			}
		}
	}
	return violations
}

func TestDeferNoPollInReentrantFuncsUnit(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	type srcPkg struct {
		path string
		src  string
	}
	sources := []srcPkg{
		{
			path: modulePath + "/internal/poll",
			src: `package poll
type Poller interface { Poll() }
type Mode interface { Poll(); isPollMode() }
type Token struct{}
func (Token) isPollMode() {}
type Noop struct{ Token }
func (Noop) Poll() {}
type Pacer struct{}
func (*Pacer) Step(Poller) {}
func (*Pacer) Flush(Poller) {}
func Flush[P Mode](*Pacer, P) {}
`,
		},
		{
			path: modulePath + "/internal/runtime/engine",
			src: `package engine
import "github.com/hajimehoshi/ekuma/internal/poll"
type ExecutionContext struct{ poll.Token }
func (*ExecutionContext) Poll() {}
func (*ExecutionContext) runFrame() {}
func (cx *ExecutionContext) CallUser() { cx.runFrame() }
func (cx *ExecutionContext) Release(p poll.Poller) {
	var pacer poll.Pacer
	pacer.Step(p)
	pacer.Flush(p)
}
func (cx *ExecutionContext) ReleaseNoPoll() {}
`,
		},
		{
			path: modulePath + "/internal/builtin",
			src: `package builtin
import (
	"github.com/hajimehoshi/ekuma/internal/poll"
	"github.com/hajimehoshi/ekuma/internal/runtime/engine"
)

func BadDeferFlush(cx *engine.ExecutionContext) {
	var pacer poll.Pacer
	defer poll.Flush(&pacer, cx)
	cx.CallUser()
}

func BadDeferHelper(cx *engine.ExecutionContext) {
	defer cx.Release(cx)
	cx.CallUser()
}

func BadDeferInClosure(cx *engine.ExecutionContext) {
	f := func() {
		defer func() {
			cx.Release(cx)
		}()
		cx.CallUser()
	}
	f()
}

func GoodExplicitFlush(cx *engine.ExecutionContext) {
	var pacer poll.Pacer
	cx.CallUser()
	poll.Flush(&pacer, cx)
}

func GoodDeferNoPoll(cx *engine.ExecutionContext) {
	defer cx.ReleaseNoPoll()
	cx.CallUser()
}

func GoodNonReentrantDeferFlush(cx *engine.ExecutionContext) {
	var pacer poll.Pacer
	defer poll.Flush(&pacer, cx)
}
`,
		},
	}

	imported := mapImporter{}
	var pkgs []checkedPackage
	for _, sp := range sources {
		f, err := parser.ParseFile(fset, sp.path+".go", sp.src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", sp.path, err)
		}
		info := &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Instances:  map[*ast.Ident]types.Instance{},
		}
		cfg := types.Config{
			Importer: imported,
		}
		pkg, err := cfg.Check(sp.path, fset, []*ast.File{f}, info)
		if err != nil {
			t.Fatalf("typecheck %s: %v", sp.path, err)
		}
		imported[sp.path] = pkg
		pkgs = append(pkgs, checkedPackage{
			path:  sp.path,
			fset:  fset,
			files: []*ast.File{f},
			pkg:   pkg,
			info:  *info,
		})
	}

	prog := &program{pkgs: pkgs}
	violations := checkDeferNoPollInReentrantFuncs(t, prog)
	got := map[string]bool{}
	for _, v := range violations {
		got[v.owner] = true
	}
	for _, name := range []string{
		"builtin.BadDeferFlush",
		"builtin.BadDeferHelper",
		"builtin.BadDeferInClosure",
	} {
		if !got[name] {
			t.Errorf("expected violation for %s, got none (violations: %+v)", name, violations)
		}
	}
	for _, name := range []string{
		"builtin.GoodExplicitFlush",
		"builtin.GoodDeferNoPoll",
		"builtin.GoodNonReentrantDeferFlush",
	} {
		if got[name] {
			t.Errorf("unexpected violation for %s (violations: %+v)", name, violations)
		}
	}
}
